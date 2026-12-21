package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"liking/internal/corecfg"
	"liking/internal/db"
	"liking/internal/wsproto"
)

const (
	hubWriteTimeout    = 10 * time.Second
	hubReadTimeout     = 30 * time.Second
	applyAckTimeout    = 2 * time.Minute
	hubMaxReadBytes    = 4 << 20
	hubWriteTimeoutMax = 5 * time.Minute
)

func writeTimeoutFor(size int) time.Duration {
	const perMB = 3 * time.Second
	d := hubWriteTimeout + time.Duration(size/(1<<20))*perMB
	if d > hubWriteTimeoutMax {
		return hubWriteTimeoutMax
	}
	return d
}

type userLivePart struct {
	up, down int64
	serverID int64
	at       time.Time
}

type Hub struct {
	DB              *sql.DB
	OnTrafficUpdate func(userID int64)
	Redispatch      func(serverIDs []int64)
	// OnMetrics, when set, receives one snapshot per stats frame for
	// stage-3 per-minute metrics persistence. cpuPct is nil when the
	// agent reports no CPU (old agents), memPct nil without memory data.
	OnMetrics func(serverID int64, cpuPct, memPct, load1 *float64, upBps, downBps int64)

	mu    sync.RWMutex
	conns map[int64]*agentConn

	userLiveMu sync.Mutex
	userParts  map[int64]map[int64]userLivePart // userID -> inboundID -> bps
	userPartAt map[int64]time.Time              // serverID -> last stats time

	portMu sync.Mutex
	ports  map[int64]map[int]portLive // serverID -> listen port -> bps
	portAt map[int64]time.Time

	wgMu     sync.Mutex
	wgCursor map[string]wgCursor // serverID:clientID -> last kernel reading
	wgReport map[int64]wgReport

	// Tailscale billing cursors (v0.15.0), keyed serverID:deviceID —
	// per device, not per client, because one user has many devices
	// with independent counters. tsUnmatched accumulates bytes whose
	// device the panel cannot name; they are billed to nobody, ever
	// (no exclusion-style claiming, same rule as WG since v0.13.0).
	tsMu        sync.Mutex
	tsCursor    map[string]wgCursor
	// tsCursorLoaded flips once the persisted cursors (migration
	// 0039) have been merged into tsCursor; before that the map is
	// only this process's own writes. Weekly scan 2026-12-21 S-04.
	tsCursorLoaded bool
	tsUnmatched map[int64]int64 // serverID -> unattributed bytes
	// tsUnmatchedSeen tracks the last cumulative counters per
	// unattributed peer so tsUnmatched accumulates deltas only
	// (weekly scan 2026-12-21: it previously re-added the full
	// cumulative counters every frame, inflating the figure).
	tsUnmatchedSeen map[string][2]int64 // serverID|peerkey -> {rx, tx}
	tsExitRep   map[int64]tsExitReport

	// O-B8: traffic persistence failures used to be a lone log line
	// while the bytes were silently lost (BUG-02). They are counted
	// here so the loss is at least visible and queryable.
	trafficFailCount   atomic.Int64
	trafficFailLogUnix atomic.Int64

	// v0.11.0 #3: cores and last_seen used to be written to SQLite on
	// every frame (~60% of all write transactions were value-identical
	// rewrites). The in-memory copies below are the comparison source;
	// the DB write happens only when the value actually changes
	// (cores) or at most once per lastSeenFlushInterval (last_seen).
	// Offline thresholds (90s/600s) are far above the flush interval.
	persistMu       sync.Mutex
	coresSeen       map[int64]string
	lastSeenFlushAt map[int64]time.Time
}

const lastSeenFlushInterval = 30 * time.Second

// setServerCores persists a server's core list only when it changed
// since the last successful write this process made.
func (h *Hub) setServerCores(serverID int64, cores []string) {
	joined := strings.Join(cores, ",")
	h.persistMu.Lock()
	if h.coresSeen == nil {
		h.coresSeen = map[int64]string{}
	}
	seen, ok := h.coresSeen[serverID]
	h.persistMu.Unlock()
	if ok && seen == joined {
		return
	}
	if err := db.SetServerCores(h.DB, serverID, cores); err != nil {
		return
	}
	h.persistMu.Lock()
	h.coresSeen[serverID] = joined
	h.persistMu.Unlock()
}

// touchServerLastSeen flushes last_seen to the DB at most once per
// lastSeenFlushInterval per server; liveness in memory is unaffected.
func (h *Hub) touchServerLastSeen(serverID int64) {
	now := time.Now()
	h.persistMu.Lock()
	if h.lastSeenFlushAt == nil {
		h.lastSeenFlushAt = map[int64]time.Time{}
	}
	last := h.lastSeenFlushAt[serverID]
	if !last.IsZero() && now.Sub(last) < lastSeenFlushInterval {
		h.persistMu.Unlock()
		return
	}
	h.lastSeenFlushAt[serverID] = now
	h.persistMu.Unlock()
	_ = db.TouchServerLastSeen(h.DB, serverID)
}

// TrafficWriteFailures is the number of traffic batches that failed to
// persist since this process started.
func (h *Hub) TrafficWriteFailures() int64 {
	if h == nil {
		return 0
	}
	return h.trafficFailCount.Load()
}

// noteTrafficWriteFailure counts one failed traffic write and logs it
// at most once a minute (with the running total) so a wedged database
// is visible without flooding the log at stats-frame rate.
func (h *Hub) noteTrafficWriteFailure(where string, err error) {
	n := h.trafficFailCount.Add(1)
	now := time.Now().Unix()
	last := h.trafficFailLogUnix.Load()
	if now-last >= 60 && h.trafficFailLogUnix.CompareAndSwap(last, now) {
		log.Printf("hub: traffic write failed (%s, %d total since start): %v", where, n, err)
	}
}

// wgReport is the last WireGuard stats frame from one agent. The user card
// uses it to say the entry agent is not reporting, instead of showing 0 B/s.
type wgReport struct {
	at       time.Time
	reported bool
	busy     int
	matched  int
}

type portLive struct {
	up, down int64
}

// userLiveTTL is how long a per-server live sample stays visible after the last
// successful stats tick that included that user. Empty Collect results must not
// clear it: the agent TryLock / statsquery timeout path sends no samples.
var userLiveTTL = 15 * time.Second

func NewHub(d *sql.DB) *Hub {
	return &Hub{DB: d, conns: map[int64]*agentConn{}}
}

type agentConn struct {
	serverID  int64
	osName    string
	arch      string
	ws        *websocket.Conn
	writeCh   chan []byte
	closed    chan struct{}
	closeOnce sync.Once
	pendMu    sync.Mutex
	pending   map[string]chan json.RawMessage
	idSeq     atomic.Uint64

	liveMu       sync.Mutex
	upBps        int64
	downBps      int64
	lastStatsAt  time.Time
	diskFree     int64
	diskTotal    int64
	memAvail     int64
	memTotal     int64
	loadMilli    int64
	conns        int
	coresRunning string
	caps         []string
	hasClock     bool
	clockSkewMS  int64
	ntpSynced    bool
	hasTCP       bool
	congestion   string
	qdisc        string
	hasCPU       bool
	cpuPercent   float64
	cpuCores     int
	uptimeSec    int64
}

func (a *agentConn) nextID() string {
	return strconv.FormatUint(a.idSeq.Add(1), 36)
}

func (a *agentConn) signalClose() {
	a.closeOnce.Do(func() { close(a.closed) })
}

func (h *Hub) IsOnline(id int64) bool {
	h.mu.RLock()
	_, ok := h.conns[id]
	h.mu.RUnlock()
	return ok
}

// wsAcceptOptions builds the handshake options for the agent socket
// (BUG-07). Dropping InsecureSkipVerify turns on coder/websocket's
// origin check, which is exactly the policy wanted here: a request
// WITH an Origin header (i.e. a browser) is accepted only when the
// Origin host matches the request Host; a request WITHOUT an Origin
// header (the agent, CLI tools) is untouched. The panel's configured
// public host (panel_url) is allowed as an extra origin pattern for
// deployments where a proxy rewrites Host.
func (h *Hub) wsAcceptOptions(r *http.Request) *websocket.AcceptOptions {
	opts := &websocket.AcceptOptions{}
	if h != nil && h.DB != nil {
		if raw, err := db.GetSetting(h.DB, "panel_url"); err == nil {
			if u, err := url.Parse(strings.TrimSpace(raw)); err == nil && u.Host != "" && !strings.EqualFold(u.Host, r.Host) {
				opts.OriginPatterns = []string{u.Host}
			}
		}
	}
	return opts
}

func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, h.wsAcceptOptions(r))
	if err != nil {
		log.Printf("hub: accept: %v", err)
		return
	}
	ws.SetReadLimit(hubMaxReadBytes)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	helloEnv, err := readEnvelope(ctx, ws, hubReadTimeout)
	if err != nil || helloEnv.Type != wsproto.TypeHello {
		writeError(ctx, ws, "protocol", "expected hello as first frame")
		ws.Close(websocket.StatusPolicyViolation, "no hello")
		return
	}
	var hello wsproto.Hello
	if err := json.Unmarshal(helloEnv.Payload, &hello); err != nil {
		writeError(ctx, ws, "protocol", "malformed hello")
		ws.Close(websocket.StatusPolicyViolation, "bad hello")
		return
	}
	srv, err := db.GetServerByToken(h.DB, hello.Token)
	if err != nil || srv == nil {
		ack, _ := json.Marshal(wsproto.HelloAck{Error: "unknown or revoked token"})
		writeEnvelope(ctx, ws, wsproto.Envelope{Type: wsproto.TypeHelloAck, ID: helloEnv.ID, Payload: ack})
		ws.Close(websocket.StatusPolicyViolation, "bad token")
		return
	}

	ac := &agentConn{
		serverID: srv.ID,
		arch:     hello.Arch,
		osName:   hello.OS,
		ws:       ws,
		writeCh:  make(chan []byte, 16),
		closed:   make(chan struct{}),
		pending:  map[string]chan json.RawMessage{},
		caps:     append([]string{}, hello.Caps...),
	}
	h.registerConn(ac)
	defer h.unregisterConn(ac)

	ackPayload, _ := json.Marshal(wsproto.HelloAck{ServerID: srv.ID, Name: srv.Name})
	if err := writeEnvelope(ctx, ws, wsproto.Envelope{Type: wsproto.TypeHelloAck, ID: helloEnv.ID, Payload: ackPayload}); err != nil {
		ws.Close(websocket.StatusInternalError, "ack write failed")
		return
	}
	if err := db.MarkServerOnline(h.DB, srv.ID, hello.AgentVersion, hello.OS, hello.Arch, extractIP(r), hello.Cores); err != nil {
		log.Printf("hub: MarkServerOnline: %v", err)
	}
	h.reconcileOnConnect(srv.ID, hello.LastRev)

	go h.writerLoop(ac)
	h.readerLoop(ctx, ac)
}

func (h *Hub) reconcileOnConnect(serverID int64, _ string) {
	if h.Redispatch == nil {
		return
	}
	// Always rebuild on connect. The 30s loop skips a push when ConfigRev
	// already matches, so a reconnect must force one apply: the agent may
	// have started empty. Redispatch sets that force flag.
	go h.Redispatch([]int64{serverID})
}

func (h *Hub) registerConn(ac *agentConn) {
	h.mu.Lock()
	if old, ok := h.conns[ac.serverID]; ok {
		old.signalClose()
		old.ws.Close(websocket.StatusGoingAway, "replaced")
	}
	h.conns[ac.serverID] = ac
	h.mu.Unlock()
}

func (h *Hub) unregisterConn(ac *agentConn) {
	h.mu.Lock()
	cur, ok := h.conns[ac.serverID]
	gone := ok && cur == ac
	if gone {
		delete(h.conns, ac.serverID)
	}
	h.mu.Unlock()
	ac.signalClose()
	if gone {
		h.clearUserLive(ac.serverID)
		_ = db.MarkServerOffline(h.DB, ac.serverID)
	}
}

func (h *Hub) DropAll() {
	h.mu.Lock()
	conns := make([]*agentConn, 0, len(h.conns))
	for id, ac := range h.conns {
		conns = append(conns, ac)
		delete(h.conns, id)
	}
	h.mu.Unlock()
	h.clearAllUserLive()
	for _, ac := range conns {
		ac.signalClose()
		_ = ac.ws.Close(websocket.StatusGoingAway, "panel restore")
	}
}

func (h *Hub) Drop(id int64) {
	h.mu.Lock()
	ac, ok := h.conns[id]
	if ok {
		delete(h.conns, id)
	}
	h.mu.Unlock()
	if !ok {
		return
	}
	ac.signalClose()
	_ = ac.ws.Close(websocket.StatusGoingAway, "server deleted")
	h.clearUserLive(id)
	_ = db.MarkServerOffline(h.DB, id)
}

func (h *Hub) Close() {
	h.mu.Lock()
	conns := make([]*agentConn, 0, len(h.conns))
	for _, ac := range h.conns {
		conns = append(conns, ac)
	}
	h.conns = map[int64]*agentConn{}
	h.mu.Unlock()
	h.clearAllUserLive()
	for _, ac := range conns {
		ac.signalClose()
		_ = ac.ws.Close(websocket.StatusGoingAway, "panel shutting down")
	}
}

func (h *Hub) writerLoop(ac *agentConn) {
	for {
		select {
		case <-ac.closed:
			return
		case b := <-ac.writeCh:
			ctx, cancel := context.WithTimeout(context.Background(), writeTimeoutFor(len(b)))
			err := ac.ws.Write(ctx, websocket.MessageText, b)
			cancel()
			if err != nil {
				ac.ws.Close(websocket.StatusInternalError, "write error")
				ac.signalClose()
				return
			}
		}
	}
}

func (h *Hub) readerLoop(parent context.Context, ac *agentConn) {
	for {
		ctx, cancel := context.WithTimeout(parent, hubReadTimeout)
		_, b, err := ac.ws.Read(ctx)
		cancel()
		if err != nil {
			return
		}
		var env wsproto.Envelope
		if err := json.Unmarshal(b, &env); err != nil {
			log.Printf("hub: malformed envelope from server %d: %v", ac.serverID, err)
			continue
		}
		switch env.Type {
		case wsproto.TypePing:
			pong, _ := json.Marshal(wsproto.Ping{TS: time.Now().UnixMilli()})
			ac.enqueueWrite(wsproto.Envelope{Type: wsproto.TypePong, ID: env.ID, Payload: pong})
			h.touchServerLastSeen(ac.serverID)
		case wsproto.TypeStats:
			var st wsproto.Stats
			if err := json.Unmarshal(env.Payload, &st); err != nil {
				continue
			}
			if len(st.Cores) > 0 {
				h.setServerCores(ac.serverID, st.Cores)
			}
			h.noteLive(ac, st)
			h.noteMetrics(ac, st)
			h.notePorts(ac.serverID, st)
			h.noteTSExit(ac.serverID, st.TSExit)
			statsErr := h.consumeStats(ac.serverID, st)
			// BUG-02: agents that tag their stats frame with an ID
			// wait for this ack before advancing their sample
			// cursors, so a failed batch is re-reported instead of
			// silently lost. Untagged frames (old agents) keep the
			// historical fire-and-forget behaviour.
			if env.ID != "" {
				ack := wsproto.StatsAck{OK: statsErr == nil}
				if statsErr != nil {
					ack.Error = statsErr.Error()
				}
				p, _ := json.Marshal(ack)
				ac.enqueueWrite(wsproto.Envelope{Type: wsproto.TypeStatsAck, ID: env.ID, Payload: p})
			}
		case wsproto.TypeApplyAck, wsproto.TypeHelloAck, wsproto.TypeUpgradeAck, wsproto.TypeUninstallAck, wsproto.TypeEnsureCoreAck, wsproto.TypeRemoveCoreAck, wsproto.TypeProbeAck, wsproto.TypeKickAck, wsproto.TypeEnsureNFTAck, wsproto.TypeEnsureWGAck, wsproto.TypeRemoveWGAck, wsproto.TypeAllowPortAck, wsproto.TypeSyncTimeAck, wsproto.TypeTuneBBRAck:
			ac.dispatchAck(env)
		default:
			log.Printf("hub: server %d unknown frame %q", ac.serverID, env.Type)
		}
	}
}

func (ac *agentConn) enqueueWrite(env wsproto.Envelope) bool {
	b, err := json.Marshal(env)
	if err != nil {
		return false
	}
	timer := time.NewTimer(hubWriteTimeout)
	defer timer.Stop()
	select {
	case ac.writeCh <- b:
		return true
	case <-ac.closed:
		return false
	case <-timer.C:
		return false
	}
}

func (ac *agentConn) dispatchAck(env wsproto.Envelope) {
	ac.pendMu.Lock()
	ch, ok := ac.pending[env.ID]
	if ok {
		delete(ac.pending, env.ID)
	}
	ac.pendMu.Unlock()
	if ok {
		ch <- env.Payload
	}
}

func (h *Hub) SendRPC(serverID int64, typ string, payload any, timeout time.Duration) (json.RawMessage, error) {
	h.mu.RLock()
	ac, ok := h.conns[serverID]
	h.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("Agent 不在线")
	}
	if timeout <= 0 {
		timeout = applyAckTimeout
	}
	id := ac.nextID()
	ch := make(chan json.RawMessage, 1)
	ac.pendMu.Lock()
	ac.pending[id] = ch
	ac.pendMu.Unlock()
	defer func() {
		ac.pendMu.Lock()
		delete(ac.pending, id)
		ac.pendMu.Unlock()
	}()

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if !ac.enqueueWrite(wsproto.Envelope{Type: typ, ID: id, Payload: raw}) {
		return nil, errors.New("连接在回复前断开")
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ack := <-ch:
		return ack, nil
	case <-timer.C:
		return nil, errors.New("等待 Agent 回复超时")
	case <-ac.closed:
		return nil, errors.New("连接在回复前断开")
	}
}

func (h *Hub) SendApply(serverID int64, cfg wsproto.ApplyConfig) error {
	raw, err := h.SendRPC(serverID, wsproto.TypeApply, cfg, applyAckTimeout)
	if err != nil {
		if err.Error() == "Agent 不在线" {
			return fmt.Errorf("server %d not connected", serverID)
		}
		return err
	}
	var ack wsproto.ApplyAck
	if err := json.Unmarshal(raw, &ack); err != nil {
		return fmt.Errorf("malformed apply_ack: %w", err)
	}
	if len(ack.Cores) > 0 {
		h.setServerCores(serverID, ack.Cores)
	}
	if !ack.OK {
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			return fmt.Errorf("配置下发被拒绝")
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

func (h *Hub) HasCap(id int64, cap string) bool {
	if cap == "" {
		return false
	}
	h.mu.RLock()
	ac, ok := h.conns[id]
	h.mu.RUnlock()
	if !ok {
		return false
	}
	for _, c := range ac.caps {
		if c == cap {
			return true
		}
	}
	return false
}

func (h *Hub) ConnMeta(id int64) (osName, arch string, ok bool) {
	h.mu.RLock()
	ac, exists := h.conns[id]
	h.mu.RUnlock()
	if !exists {
		return "", "", false
	}
	return ac.osName, ac.arch, true
}

func (h *Hub) Health(id int64) (wsproto.Stats, bool) {
	h.mu.RLock()
	ac, exists := h.conns[id]
	h.mu.RUnlock()
	if !exists {
		return wsproto.Stats{}, false
	}
	ac.liveMu.Lock()
	defer ac.liveMu.Unlock()
	if ac.lastStatsAt.IsZero() || time.Since(ac.lastStatsAt) > 90*time.Second {
		return wsproto.Stats{}, false
	}
	var running []string
	if ac.coresRunning != "" {
		running = strings.Split(ac.coresRunning, ",")
	}
	return wsproto.Stats{
		DiskFree:     ac.diskFree,
		DiskTotal:    ac.diskTotal,
		MemAvail:     ac.memAvail,
		MemTotal:     ac.memTotal,
		LoadMilli:    ac.loadMilli,
		Conns:        ac.conns,
		CoresRunning: running,
		HasClock:     ac.hasClock,
		ClockSkewMS:  ac.clockSkewMS,
		NTPSynced:    ac.ntpSynced,
		HasTCP:       ac.hasTCP,
		Congestion:   ac.congestion,
		Qdisc:        ac.qdisc,
		HasCPU:       ac.hasCPU,
		CPUPercent:   ac.cpuPercent,
		CPUCores:     ac.cpuCores,
		UptimeSec:    ac.uptimeSec,
	}, true
}

// Clock is the last measured skew for an online agent. ok is false until
// the agent has reported a clock sample or a manual align has finished.
func (h *Hub) Clock(id int64) (skewMS int64, ntp, ok bool) {
	h.mu.RLock()
	ac, exists := h.conns[id]
	h.mu.RUnlock()
	if !exists {
		return 0, false, false
	}
	ac.liveMu.Lock()
	defer ac.liveMu.Unlock()
	if !ac.hasClock {
		return 0, false, false
	}
	return ac.clockSkewMS, ac.ntpSynced, true
}

// NoteClock stores a skew measured by a manual align so the card updates
// before the next stats frame.
func (h *Hub) NoteClock(id int64, skewMS int64, ntp bool) {
	h.mu.RLock()
	ac, exists := h.conns[id]
	h.mu.RUnlock()
	if !exists {
		return
	}
	ac.liveMu.Lock()
	ac.hasClock = true
	ac.clockSkewMS = skewMS
	ac.ntpSynced = ntp
	ac.liveMu.Unlock()
}

// TCP is the last reported congestion control and qdisc for an online agent.
func (h *Hub) TCP(id int64) (congestion, qdisc string, ok bool) {
	h.mu.RLock()
	ac, exists := h.conns[id]
	h.mu.RUnlock()
	if !exists {
		return "", "", false
	}
	ac.liveMu.Lock()
	defer ac.liveMu.Unlock()
	if !ac.hasTCP {
		return "", "", false
	}
	return ac.congestion, ac.qdisc, true
}

// NoteTCP stores a tune result so the card updates before the next stats frame.
func (h *Hub) NoteTCP(id int64, congestion, qdisc string) {
	h.mu.RLock()
	ac, exists := h.conns[id]
	h.mu.RUnlock()
	if !exists {
		return
	}
	ac.liveMu.Lock()
	ac.hasTCP = congestion != "" || qdisc != ""
	ac.congestion = congestion
	ac.qdisc = qdisc
	ac.liveMu.Unlock()
}

func (h *Hub) Live(id int64) (up, down int64, ok bool) {
	h.mu.RLock()
	ac, exists := h.conns[id]
	h.mu.RUnlock()
	if !exists {
		return 0, 0, false
	}
	ac.liveMu.Lock()
	defer ac.liveMu.Unlock()
	if ac.lastStatsAt.IsZero() || time.Since(ac.lastStatsAt) > 90*time.Second {
		return 0, 0, false
	}
	return ac.upBps, ac.downBps, true
}

func (h *Hub) noteLive(ac *agentConn, st wsproto.Stats) {
	now := time.Now()
	ac.liveMu.Lock()
	defer ac.liveMu.Unlock()
	ac.diskFree = st.DiskFree
	ac.diskTotal = st.DiskTotal
	ac.memAvail = st.MemAvail
	ac.memTotal = st.MemTotal
	ac.loadMilli = st.LoadMilli
	ac.conns = st.Conns
	ac.coresRunning = strings.Join(st.CoresRunning, ",")
	if st.HasClock {
		ac.hasClock = true
		ac.clockSkewMS = st.ClockSkewMS
		ac.ntpSynced = st.NTPSynced
	}
	if st.HasTCP {
		ac.hasTCP = true
		ac.congestion = st.Congestion
		ac.qdisc = st.Qdisc
	}
	// An agent that reports any CPU field is a CPU-reporting agent; old
	// agents send none of them and hasCPU stays false, so the panel can
	// hide the CPU row instead of showing a fabricated 0%.
	if st.HasCPU || st.CPUCores > 0 || st.UptimeSec > 0 {
		ac.hasCPU = true
		ac.cpuPercent = st.CPUPercent
		ac.cpuCores = st.CPUCores
		ac.uptimeSec = st.UptimeSec
	}
	if st.HasNet {
		ac.upBps = st.NetUp
		ac.downBps = st.NetDown
		ac.lastStatsAt = now
		return
	}
	var up, down int64
	for _, s := range st.Samples {
		up += s.Up
		down += s.Down
	}
	if !ac.lastStatsAt.IsZero() {
		dt := now.Sub(ac.lastStatsAt).Seconds()
		if dt > 0.2 {
			ac.upBps = int64(float64(up) / dt)
			ac.downBps = int64(float64(down) / dt)
		}
	}
	ac.lastStatsAt = now
}

// noteMetrics forwards one stats frame to the metrics sink (stage 3).
// CPU stays nil for agents that never report it, so history charts show
// a gap instead of a fabricated 0%.
func (h *Hub) noteMetrics(ac *agentConn, st wsproto.Stats) {
	if h.OnMetrics == nil {
		return
	}
	ac.liveMu.Lock()
	up, down := ac.upBps, ac.downBps
	ac.liveMu.Unlock()
	var cpuPct, memPct, load1 *float64
	if st.HasCPU {
		v := st.CPUPercent
		cpuPct = &v
	}
	if st.MemTotal > 0 && st.MemAvail >= 0 && st.MemAvail <= st.MemTotal {
		v := float64(st.MemTotal-st.MemAvail) * 100 / float64(st.MemTotal)
		memPct = &v
	}
	v := float64(st.LoadMilli) / 1000
	load1 = &v
	h.OnMetrics(ac.serverID, cpuPct, memPct, load1, up, down)
}

type liveBytes struct{ up, down int64 }

func billBytes(n int64, mult float64) (int64, bool) {
	const maxSample = int64(1) << 40
	if n < 0 || n > maxSample {
		return 0, false
	}
	if n == 0 {
		return 0, true
	}
	if math.IsNaN(mult) || math.IsInf(mult, 0) || mult <= 0 {
		return 0, false
	}
	if mult > 1000 {
		mult = 1000
	}
	prod := float64(n) * mult
	if math.IsNaN(prod) || math.IsInf(prod, 0) || prod < 0 || prod >= 9223372036854775808 {
		return 0, false
	}
	return int64(prod), true
}

// consumeStats persists one stats frame's traffic. The returned error
// reports whether the billing writes landed; the caller turns it into
// a stats_ack so the agent only advances its sample cursors after the
// panel has the bytes (BUG-02). A nil error with nothing to write is
// a success.
func (h *Hub) consumeStats(serverID int64, st wsproto.Stats) error {
	reported := st.HasWGPeers && len(st.WGPeers) > 0
	var skipWGEmail map[string]struct{}
	var firstErr error
	if reported {
		var err error
		skipWGEmail, err = h.applyWGPeers(serverID, st.WGPeers)
		if err != nil {
			firstErr = err
		}
	}
	h.noteWGReport(serverID, reported, st.WGPeers, len(skipWGEmail))
	if st.HasTSPeers && len(st.TSPeers) > 0 {
		if err := h.applyTSPeers(serverID, st.TSPeers); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := h.applySamples(serverID, st.Samples, skipWGEmail, st.FrameID); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func (h *Hub) noteWGReport(serverID int64, reported bool, peers []wsproto.WGPeerStat, matched int) {
	busy := 0
	for _, p := range peers {
		if p.Rx < 0 || p.Tx < 0 || wgPeerUnbilled(p.AllowedIPs) {
			continue
		}
		if !wgPeerCustomerShaped(p) || (p.Rx == 0 && p.Tx == 0) {
			continue
		}
		busy++
	}
	h.wgMu.Lock()
	defer h.wgMu.Unlock()
	if h.wgReport == nil {
		h.wgReport = map[int64]wgReport{}
	}
	h.wgReport[serverID] = wgReport{at: time.Now(), reported: reported, busy: busy, matched: matched}
}

// WGStats is "ok", "missing", or "unmatched" for the user card.
// A silent frame means this agent is not sending kernel peers.
func (h *Hub) WGStats(serverID int64) string {
	if h == nil {
		return "missing"
	}
	h.wgMu.Lock()
	rep, ok := h.wgReport[serverID]
	h.wgMu.Unlock()
	if !ok || time.Since(rep.at) > 20*time.Second || !rep.reported {
		return "missing"
	}
	if rep.busy > 0 && rep.matched == 0 {
		return "unmatched"
	}
	return "ok"
}

func (h *Hub) applyStats(serverID int64, samples []wsproto.Sample) {
	_ = h.applySamples(serverID, samples, nil, "")
}

// applySamples bills one batch of per-user samples. It returns the
// AddTrafficBatch error (nil when there was nothing to write) so the
// stats path can tell the agent whether its cursors may advance.
// When frameID is set the batch is billed idempotently (T-01): a
// re-delivered frame that already landed is a success with no writes.
func (h *Hub) applySamples(serverID int64, samples []wsproto.Sample, skipWGEmail map[string]struct{}, frameID string) error {
	day := db.ClockDay(h.DB)
	var touched map[int64]struct{}
	var live map[int64]map[int64]liveBytes
	var items []db.TrafficWrite
	// v0.11.0 #6: batch preload. This loop used to run 4–5 queries per
	// sample (client by identity, inbound, user, package); the frame's
	// distinct identities / inbounds / users are now resolved in three
	// queries total. A preload failure aborts the frame (the agent
	// re-delivers it) instead of silently skipping billed samples.
	var identities []string
	for _, s := range samples {
		if s.Email == "" || strings.HasPrefix(s.Email, "relay.") {
			continue
		}
		if s.Up < 0 || s.Down < 0 || (s.Up == 0 && s.Down == 0) {
			continue
		}
		identities = append(identities, s.Email)
	}
	clientsByIdentity, err := db.ClientsByIdentities(h.DB, identities)
	if err != nil {
		return err
	}
	inboundIDs := make([]int64, 0, len(clientsByIdentity))
	userIDs := make([]int64, 0, len(clientsByIdentity))
	{
		seenIn := map[int64]struct{}{}
		seenUser := map[int64]struct{}{}
		for _, c := range clientsByIdentity {
			if _, ok := seenIn[c.InboundID]; !ok {
				seenIn[c.InboundID] = struct{}{}
				inboundIDs = append(inboundIDs, c.InboundID)
			}
			if _, ok := seenUser[c.UserID]; !ok {
				seenUser[c.UserID] = struct{}{}
				userIDs = append(userIDs, c.UserID)
			}
		}
	}
	inboundsByID, err := db.InboundsByIDs(h.DB, inboundIDs)
	if err != nil {
		return err
	}
	usersByID, err := db.UsersByIDs(h.DB, userIDs)
	if err != nil {
		return err
	}
	var asmInputs []trafficAssembleInput
	for _, s := range samples {
		if s.Email == "" || strings.HasPrefix(s.Email, "relay.") {
			continue
		}
		c := clientsByIdentity[s.Email]
		if c == nil {
			continue
		}
		up, down := s.Up, s.Down
		if up < 0 || down < 0 {
			continue
		}
		if up == 0 && down == 0 {
			continue
		}
		in := inboundsByID[c.InboundID]
		if in == nil || in.ServerID != serverID {
			continue
		}
		if in.Profile == corecfg.ProfileWireGuard {
			if _, skip := skipWGEmail[c.Email]; skip {
				continue
			}
		}
		u := usersByID[c.UserID]
		if u == nil {
			continue
		}
		asmInputs = append(asmInputs, trafficAssembleInput{
			User: u, In: in, Up: up, Down: down, Live: true,
		})
	}
	// v0.11.0 #15: multiplier/billing assembly is shared with the
	// WireGuard path (assembleTrafficWrites); persistence below is
	// unchanged, including the T-01 frame-idempotent write.
	asm := assembleTrafficWrites(h.DB, asmInputs, true)
	items = asm.Items
	live = asm.Live
	touched = asm.Touched
	if len(items) > 0 {
		if frameID != "" {
			applied, err := db.AddTrafficBatchIdempotent(h.DB, day, items, serverID, frameID)
			if err != nil {
				h.noteTrafficWriteFailure("samples", err)
				return err
			}
			if !applied {
				// T-01: this frame already landed once (its ack was
				// lost on the way back). Billing it again would
				// double-count the interval; report success so the
				// agent commits its cursors.
				return nil
			}
		} else if err := db.AddTrafficBatch(h.DB, day, items); err != nil {
			h.noteTrafficWriteFailure("samples", err)
			return err
		}
	}
	h.noteUserLive(serverID, live)
	if h.OnTrafficUpdate != nil {
		for uid := range touched {
			h.OnTrafficUpdate(uid)
		}
	}
	return nil
}

func (h *Hub) noteUserLive(serverID int64, live map[int64]map[int64]liveBytes) {
	if len(live) == 0 {
		return
	}
	now := time.Now()
	h.userLiveMu.Lock()
	defer h.userLiveMu.Unlock()
	if h.userParts == nil {
		h.userParts = map[int64]map[int64]userLivePart{}
	}
	if h.userPartAt == nil {
		h.userPartAt = map[int64]time.Time{}
	}
	dt := 5.0
	if prev, ok := h.userPartAt[serverID]; ok {
		d := now.Sub(prev).Seconds()
		if d > 0.2 && d < 60 {
			dt = d
		}
	}
	h.userPartAt[serverID] = now
	for uid, byIn := range live {
		parts := h.userParts[uid]
		if parts == nil {
			parts = map[int64]userLivePart{}
			h.userParts[uid] = parts
		}
		for iid, b := range byIn {
			parts[iid] = userLivePart{
				up:       int64(float64(b.up) / dt),
				down:     int64(float64(b.down) / dt),
				serverID: serverID,
				at:       now,
			}
		}
	}
	h.pruneUserLiveLocked(now)
}

func (h *Hub) pruneUserLiveLocked(now time.Time) {
	for uid, parts := range h.userParts {
		for sid, p := range parts {
			if now.Sub(p.at) > userLiveTTL {
				delete(parts, sid)
			}
		}
		if len(parts) == 0 {
			delete(h.userParts, uid)
		}
	}
}

func (h *Hub) notePorts(serverID int64, st wsproto.Stats) {
	if !st.HasPorts {
		return
	}
	now := time.Now()
	h.portMu.Lock()
	defer h.portMu.Unlock()
	if h.ports == nil {
		h.ports = map[int64]map[int]portLive{}
	}
	if h.portAt == nil {
		h.portAt = map[int64]time.Time{}
	}
	m := map[int]portLive{}
	for _, p := range st.Ports {
		if p.Port <= 0 {
			continue
		}
		m[p.Port] = portLive{up: p.UpBps, down: p.DownBps}
	}
	h.ports[serverID] = m
	h.portAt[serverID] = now
}

func (h *Hub) PortLive(serverID int64, port int) (up, down int64, ok bool) {
	h.portMu.Lock()
	defer h.portMu.Unlock()
	at := h.portAt[serverID]
	if at.IsZero() || time.Since(at) > userLiveTTL {
		return 0, 0, false
	}
	p, ok := h.ports[serverID][port]
	if !ok {
		return 0, 0, false
	}
	return p.up, p.down, true
}

func (h *Hub) InboundUserLive(inboundID int64) (up, down int64, ok bool) {
	h.userLiveMu.Lock()
	defer h.userLiveMu.Unlock()
	h.pruneUserLiveLocked(time.Now())
	for _, parts := range h.userParts {
		p, exists := parts[inboundID]
		if !exists {
			continue
		}
		up += p.up
		down += p.down
		ok = true
	}
	return
}

func (h *Hub) clearPortLive(serverID int64) {
	h.portMu.Lock()
	delete(h.ports, serverID)
	delete(h.portAt, serverID)
	h.portMu.Unlock()
}

func (h *Hub) clearUserLive(serverID int64) {
	h.clearPortLive(serverID)
	h.userLiveMu.Lock()
	defer h.userLiveMu.Unlock()
	delete(h.userPartAt, serverID)
	for uid, parts := range h.userParts {
		for iid, p := range parts {
			if p.serverID == serverID {
				delete(parts, iid)
			}
		}
		if len(parts) == 0 {
			delete(h.userParts, uid)
		}
	}
}

func (h *Hub) clearAllUserLive() {
	h.userLiveMu.Lock()
	h.userParts = nil
	h.userPartAt = nil
	h.userLiveMu.Unlock()
	h.portMu.Lock()
	h.ports = nil
	h.portAt = nil
	h.portMu.Unlock()
}

func (h *Hub) UserLive(id int64) (up, down int64, ok bool) {
	h.userLiveMu.Lock()
	defer h.userLiveMu.Unlock()
	h.pruneUserLiveLocked(time.Now())
	for _, p := range h.userParts[id] {
		up += p.up
		down += p.down
		ok = true
	}
	return
}

type UserLivePart struct {
	ServerID  int64
	InboundID int64
	Up        int64
	Down      int64
}

func (h *Hub) UserLiveParts(id int64) []UserLivePart {
	h.userLiveMu.Lock()
	defer h.userLiveMu.Unlock()
	h.pruneUserLiveLocked(time.Now())
	parts := h.userParts[id]
	out := make([]UserLivePart, 0, len(parts))
	for iid, p := range parts {
		out = append(out, UserLivePart{
			ServerID:  p.serverID,
			InboundID: iid,
			Up:        p.up,
			Down:      p.down,
		})
	}
	return out
}

func (h *Hub) AllUserLive() (up, down int64) {
	h.userLiveMu.Lock()
	defer h.userLiveMu.Unlock()
	h.pruneUserLiveLocked(time.Now())
	for _, parts := range h.userParts {
		for _, p := range parts {
			up += p.up
			down += p.down
		}
	}
	return
}

func readEnvelope(ctx context.Context, ws *websocket.Conn, timeout time.Duration) (wsproto.Envelope, error) {
	c, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, b, err := ws.Read(c)
	if err != nil {
		return wsproto.Envelope{}, err
	}
	var env wsproto.Envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return wsproto.Envelope{}, err
	}
	return env, nil
}

func writeEnvelope(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	b, err := json.Marshal(env)
	if err != nil {
		return err
	}
	c, cancel := context.WithTimeout(ctx, writeTimeoutFor(len(b)))
	defer cancel()
	return ws.Write(c, websocket.MessageText, b)
}

func writeError(ctx context.Context, ws *websocket.Conn, code, msg string) {
	p, _ := json.Marshal(wsproto.Error{Code: code, Message: msg})
	_ = writeEnvelope(ctx, ws, wsproto.Envelope{Type: wsproto.TypeError, Payload: p})
}

func extractIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
