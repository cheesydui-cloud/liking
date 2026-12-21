package server

import (
	"log"
	"strconv"
	"time"

	"liking/internal/db"
	"liking/internal/wsproto"
)

// Tailscale billing (v0.15.0). The exit agent reports cumulative
// per-device counters from `tailscale status --json`; this file turns
// them into traffic_daily rows through the same assembly as every
// other protocol (multiplier included), reusing the WireGuard cursor
// state machine (wgStep) — tailscaled counters have exactly the WG
// kernel counters' semantics, including reset-to-zero on daemon
// restart, which wgStep already handles (first drop ignored, second
// consecutive low reading confirms the reset).
//
// Attribution is by device identity only: node public key first
// (stable), Headscale node id second. A peer the device map cannot
// name is billed to NOBODY and accumulated in Hub.tsUnmatched for the
// admin status view — the v0.13.0 rule (no exclusion claiming) holds
// here without exception.
//
// One deliberate difference from WG: no catch-up on a device's
// first-ever sighting. WG can reconcile a first reading against the
// client's billed totals because one client has exactly one peer; a
// Tailscale client can have several devices whose counters sum to
// the same totals, so a first reading cannot be split without
// guessing. First sight is a baseline.
//
// Panel restarts are NOT first sightings (weekly scan 2026-12-21
// S-04): cursors persist in ts_cursors (migration 0039) and are
// committed in the same transaction as the traffic batch they
// produced (db.CommitTSBilling), so after a restart billing resumes
// from the last committed cursor and the downtime traffic is billed
// by the first frame that arrives — attributed to that arrival day,
// the same caliber as late samples elsewhere (T-06). The only bytes
// still unrecoverable are a tailscaled counter reset that happens
// entirely inside the downtime: the pre-reset tail is gone from the
// counter itself, exactly as with WG kernel counters.

func tsCursorKey(serverID, deviceID int64) string {
	return "ts:" + strconv.FormatInt(serverID, 10) + ":" + strconv.FormatInt(deviceID, 10)
}

// ensureTSCursorsLocked merges the persisted cursors into the
// in-memory map once per process. Rows only fill keys this process
// has not already advanced (at startup the map is empty; the guard
// is for safety, not a merge policy). Caller holds tsMu.
func (h *Hub) ensureTSCursorsLocked() {
	if h.tsCursorLoaded {
		return
	}
	h.tsCursorLoaded = true
	rows, err := db.LoadTSCursors(h.DB)
	if err != nil {
		// Billing falls back to in-memory behaviour for this
		// process (first sight = baseline); the next restart gets
		// another chance to load. Never block billing on it.
		log.Printf("hub: load tailscale cursors: %v", err)
		return
	}
	if h.tsCursor == nil {
		h.tsCursor = map[string]wgCursor{}
	}
	for _, r := range rows {
		key := tsCursorKey(r.ServerID, r.DeviceID)
		if _, ok := h.tsCursor[key]; ok {
			continue
		}
		h.tsCursor[key] = wgCursor{
			rx: r.Rx, tx: r.Tx, have: true,
			pendingReset: r.PendingReset, pendingRx: r.PendingRx, pendingTx: r.PendingTx,
		}
	}
}

func (h *Hub) tsDeviceForPeer(p wsproto.TSPeerStat) *db.TSDevice {
	if dv, err := db.TSDeviceByNodeKey(h.DB, p.PublicKey); err == nil && dv != nil {
		return dv
	}
	if dv, err := db.TSDeviceByHSNodeID(h.DB, p.NodeID); err == nil && dv != nil {
		return dv
	}
	return nil
}

// applyTSPeers bills one frame of exit counters. The error return
// mirrors applyWGPeers: a failed traffic write is reported so the
// stats ack can hold the frame (cursors only advance after the batch
// lands).
func (h *Hub) applyTSPeers(serverID int64, peers []wsproto.TSPeerStat) error {
	if len(peers) == 0 {
		return nil
	}
	in, err := db.TSInboundOnServer(h.DB, serverID)
	if err != nil || in == nil {
		// Counters from a server with no Tailscale node: nothing to
		// attribute to (the agent only sends them when it runs an
		// exit, so this is a stale-config race, not a billing gap).
		return nil
	}
	type resolved struct {
		peer   wsproto.TSPeerStat
		device *db.TSDevice
		client *db.Client
	}
	var found []resolved
	var unmatchedPeers []wsproto.TSPeerStat
	for _, p := range peers {
		if p.Rx < 0 || p.Tx < 0 {
			continue
		}
		dv := h.tsDeviceForPeer(p)
		if dv == nil {
			unmatchedPeers = append(unmatchedPeers, p)
			continue
		}
		c, err := db.GetClient(h.DB, in.ID, dv.UserID)
		if err != nil || c == nil {
			// A registered device whose owner holds no client on
			// this node (entitlement lapsed; the sync loop is
			// expiring the device). Its bytes are not billed to
			// anyone else, and not to a guessed client.
			unmatchedPeers = append(unmatchedPeers, p)
			continue
		}
		found = append(found, resolved{peer: p, device: dv, client: c})
	}
	if len(unmatchedPeers) > 0 {
		// Rx/Tx are cumulative tailscaled counters: accumulate only
		// the delta since this peer's last frame (a counter drop is
		// a daemon restart — count the fresh reading once).
		h.tsMu.Lock()
		if h.tsUnmatched == nil {
			h.tsUnmatched = map[int64]int64{}
		}
		if h.tsUnmatchedSeen == nil {
			h.tsUnmatchedSeen = map[string][2]int64{}
		}
		for _, p := range unmatchedPeers {
			id := p.PublicKey
			if id == "" {
				id = p.NodeID
			}
			key := strconv.FormatInt(serverID, 10) + "|" + id
			last := h.tsUnmatchedSeen[key]
			var dRx, dTx int64
			if p.Rx >= last[0] {
				dRx = p.Rx - last[0]
			} else {
				dRx = p.Rx
			}
			if p.Tx >= last[1] {
				dTx = p.Tx - last[1]
			} else {
				dTx = p.Tx
			}
			h.tsUnmatchedSeen[key] = [2]int64{p.Rx, p.Tx}
			h.tsUnmatched[serverID] += dRx + dTx
		}
		h.tsMu.Unlock()
	}
	if len(found) == 0 {
		return nil
	}

	type bill struct {
		client   *db.Client
		deviceID int64
		up, down int64
		live     bool
		key      string
		next     wgCursor
	}
	h.tsMu.Lock()
	h.ensureTSCursorsLocked()
	snap := map[string]wgCursor{}
	for _, r := range found {
		key := tsCursorKey(serverID, r.device.ID)
		if h.tsCursor != nil {
			snap[key] = h.tsCursor[key]
		}
	}
	h.tsMu.Unlock()

	var bills []bill
	for _, r := range found {
		key := tsCursorKey(serverID, r.device.ID)
		cur := snap[key]
		// First-ever sight: baseline only (see the file header).
		// wgStep with catch-up 0 does exactly that. A device with a
		// persisted cursor is not first sight — its downtime growth
		// bills as the delta.
		next, up, down, live := wgStep(cur, r.peer.Rx, r.peer.Tx, 0, 0)
		if up == 0 && down == 0 && next == cur {
			continue
		}
		bills = append(bills, bill{client: r.client, deviceID: r.device.ID, up: up, down: down, live: live, key: key, next: next})
	}
	if len(bills) == 0 {
		return nil
	}

	day := db.ClockDay(h.DB)
	var asmInputs []trafficAssembleInput
	var asmBills []bill
	var save []bill
	for _, b := range bills {
		if b.up == 0 && b.down == 0 {
			save = append(save, b)
			continue
		}
		u, err := db.GetUser(h.DB, b.client.UserID)
		if err != nil || u == nil {
			continue
		}
		asmInputs = append(asmInputs, trafficAssembleInput{
			User: u, In: in, Up: b.up, Down: b.down, Live: b.live,
		})
		asmBills = append(asmBills, b)
	}
	asm := assembleTrafficWrites(h.DB, asmInputs, false)
	save = append(save, asmBills...)
	// Traffic and the cursor positions it produced commit in ONE
	// transaction (S-04): on failure neither lands, the in-memory
	// cursors stay put, and the same deltas are recomputed next
	// frame — the same discipline applyWGPeers keeps in memory,
	// extended across process restarts.
	var states []db.TSCursor
	for _, b := range save {
		states = append(states, db.TSCursor{
			ServerID: serverID, DeviceID: b.deviceID,
			Rx: b.next.rx, Tx: b.next.tx,
			PendingReset: b.next.pendingReset,
			PendingRx:    b.next.pendingRx, PendingTx: b.next.pendingTx,
		})
	}
	if err := db.CommitTSBilling(h.DB, day, asm.Items, states); err != nil {
		h.noteTrafficWriteFailure("tailscale", err)
		return err
	}
	h.tsMu.Lock()
	if h.tsCursor == nil {
		h.tsCursor = map[string]wgCursor{}
	}
	for _, b := range save {
		h.tsCursor[b.key] = b.next
	}
	h.tsMu.Unlock()
	h.noteUserLive(serverID, asm.Live)
	if h.OnTrafficUpdate != nil {
		for uid := range asm.Touched {
			h.OnTrafficUpdate(uid)
		}
	}
	return nil
}

// tsExitReport is the last agent-reported exit status for a server.
type tsExitReport struct {
	stat *wsproto.TSExitStat
	at   time.Time
}

func (h *Hub) noteTSExit(serverID int64, stat *wsproto.TSExitStat) {
	if stat == nil {
		return
	}
	h.tsMu.Lock()
	defer h.tsMu.Unlock()
	if h.tsExitRep == nil {
		h.tsExitRep = map[int64]tsExitReport{}
	}
	cp := *stat
	h.tsExitRep[serverID] = tsExitReport{stat: &cp, at: time.Now()}
}

// TSExitStatus returns the freshest agent-reported exit status for a
// server (nil when the agent never reported one or it went stale).
// This is a status sync, not a probe: no latency is ever derived.
func (h *Hub) TSExitStatus(serverID int64) *wsproto.TSExitStat {
	if h == nil {
		return nil
	}
	h.tsMu.Lock()
	defer h.tsMu.Unlock()
	rep, ok := h.tsExitRep[serverID]
	if !ok || time.Since(rep.at) > 3*time.Minute {
		return nil
	}
	return rep.stat
}

// TSUnmatchedBytes reports the cumulative unattributed Tailscale
// bytes for one server (admin status view). A nonzero value means
// devices are moving traffic the panel cannot name — visible, never
// silently billed.
func (h *Hub) TSUnmatchedBytes(serverID int64) int64 {
	if h == nil {
		return 0
	}
	h.tsMu.Lock()
	defer h.tsMu.Unlock()
	return h.tsUnmatched[serverID]
}
