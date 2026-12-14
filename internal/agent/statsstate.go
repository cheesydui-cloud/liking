package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"liking/internal/wsproto"
)

// T-02: the sample cursors used to live only in memory, so an agent
// restart (upgrade, crash, host reboot) re-baselined every counter and
// silently dropped all traffic accrued while the agent was down. The
// cursors now persist in stats-state.json next to the core configs:
// committed cursors are written back (subject to the committed-side
// throttle below), and a frame that has been sent but not yet acked is
// stored with its samples and its pending cursors, so the next process
// (or the next connection) can re-deliver the exact frame instead of
// re-collecting a superset. Combined with the panel's frame-id dedupe
// (T-01) a re-delivery is billed once.
//
// Item 12 (write-amplification throttle): at a 5s stats tick the old
// code rewrote + fsynced this whole file up to twice per billable
// frame and once per empty frame — 17k–35k full rewrites per agent
// per day of pure SSD wear. Only the *committed-cursor* side is
// throttled: a commit's disk write is coalesced so committed state
// hits disk at most once per statsCommittedFlushInterval (plus a
// flush on clean shutdown via Cores.Close/FlushStatsState, and
// piggybacked on any immediate write). Pending-frame writes are NOT
// throttled: RegisterPendingFrame still persists the frame the moment
// it is registered, settling a discard still erases it from disk
// immediately, and an orphaned frame is still written out verbatim —
// the T-01/T-02 durability semantics are unchanged.
//
// Accepted crash window (per the v0.10.1 optimisation scan, item 12):
// if the process crashes inside the throttle window, the on-disk
// committed cursors can lag the in-memory ones by up to one window
// (45s of cursor advances). For a billable frame this loses nothing:
// the frame itself is still on disk as pending, is re-delivered after
// restart, the panel dedupes it by frame ID, and resolving it applies
// its Next cursors. Only bare cursor advances with no pending frame
// (empty/non-billable collects) can be lost, under-counting at most
// the traffic of one throttle window.
//
// The WireGuard listen-port cursors are display-only rates and are
// deliberately not persisted; they re-baseline on the first tick after
// a restart, exactly like the other rate-only state.

const statsStateFile = "stats-state.json"
const statsStateVersion = 1

// statsCommittedFlushInterval is the minimum spacing between disk
// writes that exist only to persist committed cursors (item 12). It
// never delays a pending-frame write. A var so tests can shrink it.
var statsCommittedFlushInterval = 45 * time.Second

type cursorSet struct {
	Xray    map[string]bytePair
	Singbox map[string]bytePair
	Clash   map[string]clashSnap
	ClashOn bool // clash cursor is primed (first-sight conns bill in full)
	Mita    map[string]bytePair
	WG      map[string]bytePair
	Flow    map[string]bytePair
	Port    map[int]bytePair
	FlowAt  time.Time
}

type pairJSON struct {
	Up   int64 `json:"u"`
	Down int64 `json:"d"`
}

type clashJSON struct {
	Up   int64  `json:"u"`
	Down int64  `json:"d"`
	User string `json:"user,omitempty"`
}

type cursorJSON struct {
	Xray    map[string]pairJSON  `json:"xray,omitempty"`
	Singbox map[string]pairJSON  `json:"singbox,omitempty"`
	Clash   map[string]clashJSON `json:"clash,omitempty"`
	ClashOn bool                 `json:"clash_on,omitempty"`
	Mita    map[string]pairJSON  `json:"mita,omitempty"`
	WG      map[string]pairJSON  `json:"wg,omitempty"`
	Flow    map[string]pairJSON  `json:"flow,omitempty"`
	Port    map[string]pairJSON  `json:"port,omitempty"`
	FlowAt  int64                `json:"flow_at,omitempty"` // unix nano
}

// pendingFrameState is one billable stats frame that has been collected
// (and possibly sent) but whose cursors are not committed yet. Next is
// the cursor set that becomes committed when the panel acks the frame.
type pendingFrameState struct {
	FrameID string           `json:"frame_id"`
	Samples []wsproto.Sample `json:"samples"`
	Next    cursorJSON       `json:"next"`
}

type statsStateJSON struct {
	Version   int                `json:"version"`
	Committed cursorJSON         `json:"committed"`
	Pending   *pendingFrameState `json:"pending,omitempty"`
}

func pairsToJSON(m map[string]bytePair) map[string]pairJSON {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]pairJSON, len(m))
	for k, v := range m {
		out[k] = pairJSON{Up: v.up, Down: v.down}
	}
	return out
}

func pairsFromJSON(m map[string]pairJSON) map[string]bytePair {
	out := make(map[string]bytePair, len(m))
	for k, v := range m {
		out[k] = bytePair{up: v.Up, down: v.Down}
	}
	return out
}

func (cs cursorSet) toJSON() cursorJSON {
	j := cursorJSON{
		Xray:    pairsToJSON(cs.Xray),
		Singbox: pairsToJSON(cs.Singbox),
		Mita:    pairsToJSON(cs.Mita),
		WG:      pairsToJSON(cs.WG),
		Flow:    pairsToJSON(cs.Flow),
		ClashOn: cs.ClashOn,
	}
	if len(cs.Clash) > 0 {
		j.Clash = make(map[string]clashJSON, len(cs.Clash))
		for k, v := range cs.Clash {
			j.Clash[k] = clashJSON{Up: v.up, Down: v.down, User: v.user}
		}
	}
	if len(cs.Port) > 0 {
		j.Port = make(map[string]pairJSON, len(cs.Port))
		for k, v := range cs.Port {
			j.Port[strconv.Itoa(k)] = pairJSON{Up: v.up, Down: v.down}
		}
	}
	if !cs.FlowAt.IsZero() {
		j.FlowAt = cs.FlowAt.UnixNano()
	}
	return j
}

func (j cursorJSON) toSet() cursorSet {
	cs := cursorSet{
		Xray:    pairsFromJSON(j.Xray),
		Singbox: pairsFromJSON(j.Singbox),
		Mita:    pairsFromJSON(j.Mita),
		WG:      pairsFromJSON(j.WG),
		Flow:    pairsFromJSON(j.Flow),
		ClashOn: j.ClashOn,
		Clash:   make(map[string]clashSnap, len(j.Clash)),
		Port:    make(map[int]bytePair, len(j.Port)),
	}
	for k, v := range j.Clash {
		cs.Clash[k] = clashSnap{up: v.Up, down: v.Down, user: v.User}
	}
	for k, v := range j.Port {
		if n, err := strconv.Atoi(k); err == nil {
			cs.Port[n] = bytePair{up: v.Up, down: v.Down}
		}
	}
	if j.FlowAt != 0 {
		cs.FlowAt = time.Unix(0, j.FlowAt)
	}
	return cs
}

// coreCumul sums the cumulative-counter sources (xray, sing-box
// v2ray_api, mita, WG email fallback) per email. The T-03 merge
// compares these totals against the mark-flow totals to tell a live
// core counter from a splice-frozen one.
func (cs cursorSet) coreCumul() map[string]bytePair {
	out := map[string]bytePair{}
	add := func(m map[string]bytePair) {
		for k, v := range m {
			a := out[k]
			a.up += v.up
			a.down += v.down
			out[k] = a
		}
	}
	add(cs.Xray)
	add(cs.Singbox)
	add(cs.Mita)
	add(cs.WG)
	return out
}

func copyPairs(m map[string]bytePair) map[string]bytePair {
	out := make(map[string]bytePair, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func copyClash(m map[string]clashSnap) map[string]clashSnap {
	out := make(map[string]clashSnap, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func copyPorts(m map[int]bytePair) map[int]bytePair {
	out := make(map[int]bytePair, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// currentCursorSet snapshots the committed cursors. Callers hold
// collectMu (all cursor writes are collect-serialised); wgLast is
// additionally guarded by c.mu.
func (c *Cores) currentCursorSet() cursorSet {
	c.mu.Lock()
	wg := copyPairs(c.wgLast)
	c.mu.Unlock()
	return cursorSet{
		Xray:    copyPairs(c.xrayLast),
		Singbox: copyPairs(c.singboxStatsLast),
		Clash:   copyClash(c.clashLast),
		ClashOn: c.clashPrimed,
		Mita:    copyPairs(c.mitaLast),
		WG:      wg,
		Flow:    copyPairs(c.flowLast),
		Port:    copyPorts(c.portLast),
		FlowAt:  c.flowAt,
	}
}

func (c *Cores) applyCursorSet(cs cursorSet) {
	c.xrayLast = copyPairs(cs.Xray)
	c.singboxStatsLast = copyPairs(cs.Singbox)
	c.clashLast = copyClash(cs.Clash)
	c.clashPrimed = cs.ClashOn
	c.mitaLast = copyPairs(cs.Mita)
	c.mu.Lock()
	c.wgLast = copyPairs(cs.WG)
	c.mu.Unlock()
	c.flowLast = copyPairs(cs.Flow)
	c.portLast = copyPorts(cs.Port)
	c.flowAt = cs.FlowAt
}

// saveStatsStateLocked persists {committed cursors, pending frame}.
// c.stateMu must be held. Write failures are logged, never fatal: the
// in-memory cursors stay authoritative for this process.
func (c *Cores) saveStatsStateLocked() {
	if c.dir == "" {
		return
	}
	st := statsStateJSON{Version: statsStateVersion, Committed: c.currentCursorSet().toJSON()}
	if c.pendingFrame != nil {
		st.Pending = c.pendingFrame
	} else if c.recoveredFrame != nil {
		st.Pending = c.recoveredFrame
	}
	data, err := json.Marshal(st)
	if err != nil {
		log.Printf("agent: encode stats state: %v", err)
		return
	}
	path := filepath.Join(c.dir, statsStateFile)
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		log.Printf("agent: write stats state: %v", err)
		return
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		log.Printf("agent: write stats state: %v", err)
		return
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		log.Printf("agent: sync stats state: %v", err)
		return
	}
	if err := f.Close(); err != nil {
		log.Printf("agent: close stats state: %v", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		log.Printf("agent: rename stats state: %v", err)
		return
	}
	// Every successful write persists the full current state, so it
	// also satisfies the committed-cursor throttle: reset its clock
	// and clear the dirty flag (item 12).
	c.lastCommittedFlush = time.Now()
	c.committedDirty = false
	c.statsStateWrites++
}

// FlushStatsState forces out committed cursors that the item-12
// throttle is holding back. Cores.Close calls it, so a clean shutdown
// (or a self-upgrade restart) loses nothing to the throttle window.
func (c *Cores) FlushStatsState() {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.committedDirty {
		c.saveStatsStateLocked()
	}
}

// loadStatsState restores committed cursors and any un-acked frame a
// previous process left behind. A missing file is the normal first-run
// case; a corrupt file is moved aside and collection re-baselines
// (the pre-T-02 behaviour) rather than crash-looping the agent.
func (c *Cores) loadStatsState() {
	if c.dir == "" {
		return
	}
	path := filepath.Join(c.dir, statsStateFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var st statsStateJSON
	if err := json.Unmarshal(data, &st); err != nil || st.Version != statsStateVersion {
		log.Printf("agent: stats state unreadable, re-baselining: %v", err)
		_ = os.Rename(path, path+".bad")
		return
	}
	c.applyCursorSet(st.Committed.toSet())
	if st.Pending != nil && st.Pending.FrameID != "" {
		c.recoveredFrame = st.Pending
		log.Printf("agent: recovered un-acked stats frame %s (%d samples), will re-deliver", st.Pending.FrameID, len(st.Pending.Samples))
	}
}

// RegisterPendingFrame assigns a durable frame ID to the open collect's
// samples and persists the pending frame (samples + the cursor set that
// commit will apply). Call it after BeginCollect and before sending.
// The ID survives resends and restarts; see wsproto.Stats.FrameID.
func (c *Cores) RegisterPendingFrame(samples []wsproto.Sample) string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		// crypto/rand does not fail on supported platforms; fall back to
		// a time-derived ID rather than blocking collection.
		n := time.Now().UnixNano()
		for i := range raw {
			raw[i] = byte(n >> (uint(i%8) * 8))
		}
	}
	id := hex.EncodeToString(raw[:])
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	next := cursorSet{}
	if c.pendingNext != nil {
		next = *c.pendingNext
	} else {
		next = c.currentCursorSet()
	}
	cp := make([]wsproto.Sample, len(samples))
	copy(cp, samples)
	c.pendingFrame = &pendingFrameState{FrameID: id, Samples: cp, Next: next.toJSON()}
	c.saveStatsStateLocked()
	return id
}

// RecoveredFrame returns the un-acked frame left by a previous process
// or a previous connection, if any. While one is outstanding the agent
// must resolve it before collecting anew: its samples may already be
// billed at the panel, and a fresh collect from the old cursors would
// bill the same bytes again under a new frame ID.
func (c *Cores) RecoveredFrame() (string, []wsproto.Sample, bool) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.recoveredFrame == nil {
		return "", nil, false
	}
	cp := make([]wsproto.Sample, len(c.recoveredFrame.Samples))
	copy(cp, c.recoveredFrame.Samples)
	return c.recoveredFrame.FrameID, cp, true
}

// ResolveRecoveredFrame settles the recovered frame after the panel's
// ack: commit applies its pending cursors; discard (the panel said the
// batch was NOT persisted) drops it and collection re-reads the same
// interval from the still-uncommitted cursors.
func (c *Cores) ResolveRecoveredFrame(commit bool) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.recoveredFrame == nil {
		return
	}
	if commit {
		c.applyCursorSet(c.recoveredFrame.Next.toSet())
	}
	c.recoveredFrame = nil
	c.saveStatsStateLocked()
}
