package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"liking/internal/version"
	"liking/internal/wsproto"
)

var (
	errSelfRestart = errors.New("self-restart")
	errUninstalled = errors.New("uninstalled")
)

const agentMaxReadBytes = 16 << 20

// statsAckTimeout bounds how long a stats frame waits for the panel's
// stats_ack before the frame is re-sent verbatim (T-01). The panel
// answers synchronously after persisting, so this only fires when the
// ack is lost or the panel predates stats_ack. After maxStatsResends
// unanswered re-sends the frame is discarded and the interval is
// re-collected under a fresh frame ID.
const statsAckTimeout = 15 * time.Second
const maxStatsResends = 2

type Config struct {
	ConnectURL string
	Token      string
	TokenFile  string
	Dir        string
	Insecure   bool
}

type Agent struct {
	cfg     Config
	cores   *Cores
	fwd     *Forwarder
	lastRev string
	revMu   sync.Mutex
	writeMu sync.Mutex
	exit    func(int)

	clockMu     sync.Mutex
	clockKnown  bool
	clockSkewMS int64
	clockNTP    bool

	cpu cpuSampler
}

func Run(ctx context.Context, cfg Config) error {
	if err := os.MkdirAll(cfg.Dir, 0o750); err != nil {
		return err
	}
	if n, err := reapplySavedAllows(cfg.Dir); err != nil {
		log.Printf("agent: 恢复放行端口: %v", err)
	} else if n > 0 {
		log.Printf("agent: 已恢复 %d 个放行端口", n)
	}
	a := &Agent{cfg: cfg, cores: NewCores(cfg.Dir), fwd: NewForwarder(), exit: os.Exit}
	defer a.cores.Close()
	defer a.fwd.Close()
	backoff := time.Second
	for {
		err := a.session(ctx)
		if errors.Is(err, errSelfRestart) {
			a.exit(0)
			return nil
		}
		if errors.Is(err, errUninstalled) {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			log.Printf("agent: %v", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (a *Agent) session(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	u, err := url.Parse(a.cfg.ConnectURL)
	if err != nil {
		return err
	}
	switch u.Scheme {
	case "wss", "https":
		u.Scheme = "wss"
	case "ws", "http":
		u.Scheme = "ws"
		if !a.cfg.Insecure {
			return fmt.Errorf("明文 ws:// 需要 --insecure-connect")
		}
	default:
		return fmt.Errorf("不支持的 connect URL: %s", a.cfg.ConnectURL)
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
	defer dialCancel()
	opts := &websocket.DialOptions{HTTPClient: &http.Client{Timeout: 15 * time.Second}}
	ws, _, err := websocket.Dial(dialCtx, u.String(), opts)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer ws.Close(websocket.StatusNormalClosure, "bye")
	ws.SetReadLimit(agentMaxReadBytes)

	a.revMu.Lock()
	lastRev := a.lastRev
	a.revMu.Unlock()
	hello, _ := json.Marshal(wsproto.Hello{
		Token:        a.cfg.Token,
		AgentVersion: version.Version,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		LastRev:      lastRev,
		Cores:        detectedCores(),
		Caps:         []string{wsproto.CapCores, wsproto.CapProbe, wsproto.CapKick, wsproto.CapNFT, wsproto.CapWG, wsproto.CapWGRemove, wsproto.CapAllowPort, wsproto.CapForward, wsproto.CapTime, wsproto.CapBBR, wsproto.CapStatsFrame},
	})
	if err := a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeHello, ID: "hello", Payload: hello}); err != nil {
		return err
	}
	env, err := readEnv(ctx, ws, 15*time.Second)
	if err != nil {
		return err
	}
	if env.Type != wsproto.TypeHelloAck {
		return fmt.Errorf("expected hello_ack, got %s", env.Type)
	}
	var ack wsproto.HelloAck
	_ = json.Unmarshal(env.Payload, &ack)
	if ack.Error != "" {
		return fmt.Errorf("hello rejected: %s", ack.Error)
	}
	log.Printf("agent: connected as server %d %s", ack.ServerID, ack.Name)
	go a.alignLoop(ctx)

	ping := time.NewTicker(10 * time.Second)
	defer ping.Stop()
	stats := time.NewTicker(5 * time.Second)
	defer stats.Stop()

	// BUG-02: a stats frame that carries traffic is committed only
	// when the panel acks that the batch was persisted (stats_ack).
	// Until then the collect stays open and its cursors un-advanced;
	// a failure ack finishes it uncommitted, and the next collect
	// re-reads the same interval from the old cursors.
	//
	// T-01: a billable frame also carries a durable FrameID (persisted
	// with the cursors, T-02). If the ack never arrives the agent
	// re-sends the *identical* frame instead of re-collecting: the
	// panel records the ID in the same transaction as the traffic, so
	// a frame that did land is acked without being billed twice, and
	// one that did not land is billed on the re-send. Only after the
	// re-sends are exhausted is the frame discarded and re-collected
	// (a fresh ID; the bounded double-bill window that remains needs
	// the panel to have billed while every ack across ~45s was lost).
	//
	// A frame left un-acked by a dropped connection or a process exit
	// is orphaned, not discarded: it becomes the recovered frame and
	// is re-delivered first on the next connection, before any new
	// collect (a fresh collect from the old cursors would bill the
	// same bytes again under a new ID if the orphan had landed).
	// pendingStats is owned by this goroutine: sends, ack handling
	// and the timeout sweep all happen in the loop below.
	type pendingStat struct {
		session  *collectSession // nil for the recovered frame
		env      wsproto.Envelope
		frameID  string
		recovery bool
		resends  int
		at       time.Time
	}
	pendingStats := map[string]pendingStat{}
	var statsSeq uint64
	// recFrame is the recovered frame awaiting resolution, if any.
	var recFrame *pendingStat
	if id, samples, ok := a.cores.RecoveredFrame(); ok {
		st, _ := json.Marshal(wsproto.Stats{FrameID: id, Samples: samples})
		recFrame = &pendingStat{
			env:      wsproto.Envelope{Type: wsproto.TypeStats, ID: "stats-rec", Payload: st},
			frameID:  id,
			recovery: true,
		}
	}
	defer func() {
		for _, p := range pendingStats {
			if p.recovery {
				continue // the cores keep it as the recovered frame
			}
			if p.frameID != "" {
				p.session.Orphan()
			} else {
				p.session.Discard()
			}
		}
	}()

	envCh := make(chan wsproto.Envelope, 8)
	errCh := make(chan error, 1)
	go func() {
		for {
			env, err := readEnv(ctx, ws, 60*time.Second)
			if err != nil {
				select {
				case errCh <- err:
				case <-ctx.Done():
				}
				return
			}
			select {
			case envCh <- env:
			case <-ctx.Done():
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-errCh:
			return err
		case env := <-envCh:
			if env.Type == wsproto.TypeStatsAck {
				if p, ok := pendingStats[env.ID]; ok {
					delete(pendingStats, env.ID)
					var ack wsproto.StatsAck
					ackErr := json.Unmarshal(env.Payload, &ack)
					failed := ackErr != nil || !ack.OK
					if failed && ackErr == nil {
						ackErr = fmt.Errorf("面板落库失败: %s", ack.Error)
					}
					if p.recovery {
						// An explicit failure ack proves the batch
						// was not persisted, so dropping the frame
						// and re-collecting cannot double-bill.
						if failed {
							log.Printf("agent: 恢复帧未落库，丢弃并重新采集: %v", ackErr)
						}
						a.cores.ResolveRecoveredFrame(!failed)
						recFrame = nil
						continue
					}
					if failed {
						log.Printf("agent: 流量上报未落库，本区间将在下个周期重报: %v", ackErr)
						p.session.Discard()
					} else {
						p.session.Commit()
					}
				}
				continue
			}
			if env.Type == wsproto.TypeApply || env.Type == wsproto.TypeEnsureCore || env.Type == wsproto.TypeRemoveCore || env.Type == wsproto.TypeProbe || env.Type == wsproto.TypeKick || env.Type == wsproto.TypeEnsureNFT || env.Type == wsproto.TypeEnsureWG || env.Type == wsproto.TypeRemoveWG || env.Type == wsproto.TypeAllowPort || env.Type == wsproto.TypeSyncTime || env.Type == wsproto.TypeTuneBBR {
				go func(env wsproto.Envelope) {
					var err error
					switch env.Type {
					case wsproto.TypeApply:
						err = a.handleApply(ctx, ws, env)
					case wsproto.TypeEnsureCore:
						err = a.handleEnsureCore(ctx, ws, env)
					case wsproto.TypeRemoveCore:
						err = a.handleRemoveCore(ctx, ws, env)
					case wsproto.TypeProbe:
						err = a.handleProbe(ctx, ws, env)
					case wsproto.TypeKick:
						err = a.handleKick(ctx, ws, env)
					case wsproto.TypeEnsureNFT:
						err = a.handleEnsureNFT(ctx, ws, env)
					case wsproto.TypeEnsureWG:
						err = a.handleEnsureWG(ctx, ws, env)
					case wsproto.TypeRemoveWG:
						err = a.handleRemoveWG(ctx, ws, env)
					case wsproto.TypeAllowPort:
						err = a.handleAllowPort(ctx, ws, env)
					case wsproto.TypeSyncTime:
						err = a.handleSyncTime(ctx, ws, env)
					case wsproto.TypeTuneBBR:
						err = a.handleTuneBBR(ctx, ws, env)
					}
					if err != nil {
						log.Printf("agent %s: %v", env.Type, err)
					}
				}(env)
				continue
			}
			if env.Type == wsproto.TypeUpgrade {
				go func(env wsproto.Envelope) {
					if err := a.handleUpgrade(ctx, ws, env); err != nil {
						if errors.Is(err, errSelfRestart) {
							a.exit(0)
							return
						}
						log.Printf("agent upgrade: %v", err)
					}
				}(env)
				continue
			}
			if env.Type == wsproto.TypeUninstall {
				if err := a.handle(ctx, ws, env); err != nil {
					if errors.Is(err, errUninstalled) {
						return err
					}
					log.Printf("agent handle: %v", err)
				}
				continue
			}
			if err := a.handle(ctx, ws, env); err != nil {
				log.Printf("agent handle: %v", err)
			}
		case <-ping.C:
			p, _ := json.Marshal(wsproto.Ping{TS: time.Now().UnixMilli()})
			if err := a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypePing, Payload: p}); err != nil {
				return err
			}
		case <-stats.C:
			// Sweep frames whose ack never arrived (older panel, or
			// the ack was lost). Frames with a durable ID are re-sent
			// verbatim: if the panel already persisted the batch its
			// frame record makes the re-send a no-op (T-01). The
			// recovered frame is re-sent without limit and never
			// discarded on timeout — without an explicit failure ack
			// its landing is unknown, and while it is unresolved no
			// new collect runs, so waiting loses nothing.
			for id, p := range pendingStats {
				if time.Since(p.at) <= statsAckTimeout {
					continue
				}
				if p.recovery || p.resends < maxStatsResends {
					if err := a.writeEnv(ctx, ws, p.env); err != nil {
						return err
					}
					p.resends++
					p.at = time.Now()
					pendingStats[id] = p
					continue
				}
				log.Printf("agent: 流量上报 %s 多次重发仍无确认，本区间将重新采集", id)
				delete(pendingStats, id)
				p.session.Discard()
			}
			// A recovered frame resolves before any new collect: its
			// samples may already be billed, and collecting from the
			// un-advanced cursors would bill them again.
			if recFrame != nil {
				if _, waiting := pendingStats[recFrame.env.ID]; !waiting {
					if err := a.writeEnv(ctx, ws, recFrame.env); err != nil {
						return err
					}
					recFrame.at = time.Now()
					pendingStats[recFrame.env.ID] = *recFrame
				}
				continue
			}
			samples, session := a.cores.BeginCollect()
			ports, hasPorts := a.cores.TakePorts()
			wgPeers, hasWG := a.cores.TakeWGPeers()
			tsPeers, tsExit, hasTS := a.cores.TakeTSStatus()
			up, down, hasNet := snapshotNet()
			diskFree, diskTotal := snapshotDisk()
			memAvail, memTotal := snapshotMem()
			skewMS, hasClock, ntpOn := a.clockSample()
			cc, qdisc, hasTCP := sampleTCP()
			cpuPct, hasCPU := a.cpu.sample()
			uptimeSec, _ := snapshotUptimeSec()
			// Frames with nothing billable keep the old
			// fire-and-forget commit; frames carrying traffic
			// wait for the panel's stats_ack (BUG-02) and carry
			// a durable frame ID (T-01/T-02).
			billable := len(samples) > 0 || hasWG || hasPorts || hasTS
			var frameID string
			if billable {
				frameID = a.cores.RegisterPendingFrame(samples)
			}
			st, _ := json.Marshal(wsproto.Stats{
				FrameID:      frameID,
				Samples:      samples,
				NetUp:        up,
				NetDown:      down,
				HasNet:       hasNet,
				Cores:        detectedCores(),
				CoresRunning: a.cores.Running(),
				DiskFree:     diskFree,
				DiskTotal:    diskTotal,
				MemAvail:     memAvail,
				MemTotal:     memTotal,
				LoadMilli:    snapshotLoadMilli(),
				Conns:        countEstablished(a.cores.ListenPorts()),
				Ports:        ports,
				HasPorts:     hasPorts,
				WGPeers:      wgPeers,
				HasWGPeers:   hasWG,
				TSPeers:      tsPeers,
				HasTSPeers:   hasTS,
				TSExit:       tsExit,
				HasClock:     hasClock,
				ClockSkewMS:  skewMS,
				NTPSynced:    ntpOn,
				HasTCP:       hasTCP,
				Congestion:   cc,
				Qdisc:        qdisc,
				HasCPU:       hasCPU,
				CPUPercent:   cpuPct,
				CPUCores:     snapshotCPUCores(),
				UptimeSec:    uptimeSec,
			})
			envOut := wsproto.Envelope{Type: wsproto.TypeStats, Payload: st}
			if billable {
				statsSeq++
				envOut.ID = "stats-" + strconv.FormatUint(statsSeq, 10)
			}
			if err := a.writeEnv(ctx, ws, envOut); err != nil {
				session.Discard()
				return err
			}
			if billable {
				pendingStats[envOut.ID] = pendingStat{session: session, env: envOut, frameID: frameID, at: time.Now()}
			} else {
				session.Commit()
			}
		}
	}
}

func (a *Agent) handle(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	switch env.Type {
	case wsproto.TypePong, wsproto.TypePing:
		return nil
	case wsproto.TypeUpgrade:
		return a.handleUpgrade(ctx, ws, env)
	case wsproto.TypeUninstall:
		return a.handleUninstall(ctx, ws, env)
	default:
		return nil
	}
}

func (a *Agent) handleUpgrade(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	var req wsproto.Upgrade
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		return a.ackUpgrade(ctx, ws, env.ID, false, "malformed upgrade")
	}
	if strings.TrimSpace(req.URL) == "" {
		return a.ackUpgrade(ctx, ws, env.ID, false, "缺少下载地址")
	}
	upCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if err := a.replaceSelf(upCtx, req); err != nil {
		return a.ackUpgrade(ctx, ws, env.ID, false, err.Error())
	}
	if err := a.ackUpgrade(ctx, ws, env.ID, true, ""); err != nil {
		log.Printf("agent upgrade ack: %v", err)
	}
	return errSelfRestart
}

func (a *Agent) handleUninstall(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	if err := a.ackUninstall(ctx, ws, env.ID, true, ""); err != nil {
		return err
	}
	if a.fwd != nil {
		a.fwd.Close()
	}
	if err := a.uninstall(); err != nil {
		log.Printf("agent uninstall: %v", err)
	}
	return errUninstalled
}

func (a *Agent) ackUpgrade(ctx context.Context, ws *websocket.Conn, id string, ok bool, errMsg string) error {
	p, _ := json.Marshal(wsproto.UpgradeAck{OK: ok, Error: errMsg, Version: version.Version})
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeUpgradeAck, ID: id, Payload: p})
}

func (a *Agent) ackUninstall(ctx context.Context, ws *websocket.Conn, id string, ok bool, errMsg string) error {
	p, _ := json.Marshal(wsproto.UninstallAck{OK: ok, Error: errMsg})
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeUninstallAck, ID: id, Payload: p})
}

func (a *Agent) alignLoop(ctx context.Context) {
	if runtime.GOOS != "linux" {
		return
	}
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			rep := AlignClock(runCtx, false)
			cancel()
			a.noteClock(rep)
			if rep.Err != nil {
				log.Printf("agent time: %v", rep.Err)
			} else if rep.Stepped {
				log.Printf("agent time: stepped %s, now %s", rep.Skew, rep.After)
			}
			timer.Reset(10 * time.Minute)
		}
	}
}

func (a *Agent) handleSyncTime(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	rep := AlignClock(runCtx, true)
	a.noteClock(rep)
	ack := wsproto.SyncTimeAck{
		OK:      rep.Err == nil,
		SkewMS:  rep.Skew.Milliseconds(),
		AfterMS: rep.After.Milliseconds(),
		Stepped: rep.Stepped,
		NTP:     rep.NTP,
	}
	if rep.Err != nil {
		ack.Error = rep.Err.Error()
	}
	p, _ := json.Marshal(ack)
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeSyncTimeAck, ID: env.ID, Payload: p})
}

func (a *Agent) handleTuneBBR(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	var req wsproto.TuneBBR
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		req.Profile = ""
	}
	rep := tuneBBR(req.Profile, a.cfg.Dir)
	ack := wsproto.TuneBBRAck{
		OK:         rep.Err == nil,
		Congestion: rep.Congestion,
		Qdisc:      rep.Qdisc,
		Changed:    rep.Changed,
		Assumed:    rep.Assumed,
	}
	if rep.Err != nil {
		ack.Error = rep.Err.Error()
	}
	p, _ := json.Marshal(ack)
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeTuneBBRAck, ID: env.ID, Payload: p})
}

func (a *Agent) noteClock(rep ClockReport) {
	if !rep.Measured {
		return
	}
	a.clockMu.Lock()
	a.clockKnown = true
	a.clockSkewMS = rep.After.Milliseconds()
	a.clockNTP = rep.NTP
	a.clockMu.Unlock()
}

func (a *Agent) clockSample() (skewMS int64, known, ntp bool) {
	a.clockMu.Lock()
	defer a.clockMu.Unlock()
	return a.clockSkewMS, a.clockKnown, a.clockNTP
}

func (a *Agent) handleEnsureCore(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	var req wsproto.CoreOp
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		return a.ackCoreOp(ctx, ws, wsproto.TypeEnsureCoreAck, env.ID, "", false, "malformed ensure_core")
	}
	name := normalizeAgentCore(req.Core)
	if !knownAgentCore(name) {
		return a.ackCoreOp(ctx, ws, wsproto.TypeEnsureCoreAck, env.ID, name, false, "未知内核")
	}
	_, err := ensureCore(name)
	cores := detectedCores()
	if err != nil {
		return a.ackCoreOp(ctx, ws, wsproto.TypeEnsureCoreAck, env.ID, name, false, err.Error(), cores)
	}
	return a.ackCoreOp(ctx, ws, wsproto.TypeEnsureCoreAck, env.ID, name, true, "", cores)
}

func (a *Agent) handleRemoveCore(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	var req wsproto.CoreOp
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		return a.ackCoreOp(ctx, ws, wsproto.TypeRemoveCoreAck, env.ID, "", false, "malformed remove_core")
	}
	name := normalizeAgentCore(req.Core)
	if !knownAgentCore(name) {
		return a.ackCoreOp(ctx, ws, wsproto.TypeRemoveCoreAck, env.ID, name, false, "未知内核")
	}
	a.cores.Remove(name)
	err := removeCoreBin(name)
	cores := detectedCores()
	if err != nil {
		return a.ackCoreOp(ctx, ws, wsproto.TypeRemoveCoreAck, env.ID, name, false, err.Error(), cores)
	}
	return a.ackCoreOp(ctx, ws, wsproto.TypeRemoveCoreAck, env.ID, name, true, "", cores)
}

func (a *Agent) ackCoreOp(ctx context.Context, ws *websocket.Conn, typ, id, core string, ok bool, errMsg string, cores ...[]string) error {
	ack := wsproto.CoreOpAck{OK: ok, Error: errMsg, Core: core}
	if len(cores) > 0 {
		ack.Cores = cores[0]
	}
	p, _ := json.Marshal(ack)
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: typ, ID: id, Payload: p})
}

func (a *Agent) handleProbe(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	var req wsproto.Probe
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		return a.ackProbe(ctx, ws, env.ID, false, "malformed probe", 0)
	}
	host := strings.TrimSpace(req.Host)
	if host == "" || req.Port < 1 || req.Port > 65535 {
		return a.ackProbe(ctx, ws, env.ID, false, "主机或端口无效", 0)
	}
	addr := net.JoinHostPort(host, strconv.Itoa(req.Port))
	dialCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	start := time.Now()
	var d net.Dialer
	conn, err := d.DialContext(dialCtx, "tcp", addr)
	if err != nil {
		msg := "超时"
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			msg = "超时"
		} else if errors.Is(err, context.DeadlineExceeded) {
			msg = "超时"
		} else {
			msg = err.Error()
		}
		return a.ackProbe(ctx, ws, env.ID, false, msg, 0)
	}
	_ = conn.Close()
	ms := time.Since(start).Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return a.ackProbe(ctx, ws, env.ID, true, "", ms)
}

func (a *Agent) ackProbe(ctx context.Context, ws *websocket.Conn, id string, ok bool, errMsg string, ms int64) error {
	p, _ := json.Marshal(wsproto.ProbeAck{OK: ok, Error: errMsg, LatencyMS: ms})
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeProbeAck, ID: id, Payload: p})
}

func (a *Agent) handleKick(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	var req wsproto.Kick
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		return a.ackKick(ctx, ws, env.ID, false, "malformed kick", 0)
	}
	closed, err := a.cores.Kick(req.Emails)
	if err != nil {
		return a.ackKick(ctx, ws, env.ID, false, err.Error(), closed)
	}
	return a.ackKick(ctx, ws, env.ID, true, "", closed)
}

func (a *Agent) ackKick(ctx context.Context, ws *websocket.Conn, id string, ok bool, errMsg string, closed int) error {
	p, _ := json.Marshal(wsproto.KickAck{OK: ok, Error: errMsg, Closed: closed})
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeKickAck, ID: id, Payload: p})
}

func (a *Agent) handleAllowPort(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	var req wsproto.AllowPort
	ack := wsproto.AllowPortAck{}
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		ack.Error = "无效请求"
	} else {
		how, err := openAllow(a.cfg.Dir, req.Port, req.Proto)
		ack.Port = req.Port
		ack.How = how
		ack.OK = err == nil
		if err != nil {
			ack.Error = err.Error()
		}
	}
	p, _ := json.Marshal(ack)
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeAllowPortAck, ID: env.ID, Payload: p})
}

func (a *Agent) handleEnsureNFT(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	err := installNFT()
	have := haveNFT()
	ok := err == nil && have
	msg := ""
	if !ok {
		if err != nil {
			msg = err.Error()
		} else {
			msg = "需要 nftables 才能拒绝中国 IP"
		}
	}
	p, _ := json.Marshal(wsproto.EnsureNFTAck{OK: ok, Error: msg, Have: have})
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeEnsureNFTAck, ID: env.ID, Payload: p})
}

func (a *Agent) handleEnsureWG(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	err := installWG()
	have := haveWG()
	ok := err == nil && have
	msg := ""
	if !ok {
		if err != nil {
			msg = err.Error()
		} else {
			msg = "安装后仍找不到 wg"
		}
	}
	p, _ := json.Marshal(wsproto.EnsureWGAck{OK: ok, Error: msg, Have: have})
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeEnsureWGAck, ID: env.ID, Payload: p})
}

func (a *Agent) handleRemoveWG(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	err := a.cores.UninstallWireGuard()
	have := haveWG()
	ok := err == nil && !have
	msg := ""
	if !ok {
		if err != nil {
			msg = err.Error()
		} else {
			msg = "卸载后仍能找到 wg"
		}
	}
	cores := detectedCores()
	if cores == nil {
		cores = []string{}
	}
	p, _ := json.Marshal(wsproto.RemoveWGAck{OK: ok, Error: msg, Have: have, Cores: cores})
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeRemoveWGAck, ID: env.ID, Payload: p})
}

func (a *Agent) handleApply(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	var cfg wsproto.ApplyConfig
	if err := json.Unmarshal(env.Payload, &cfg); err != nil {
		return a.ackApply(ctx, ws, env.ID, "", false, "malformed apply")
	}
	if err := validateForwardGuards(cfg); err != nil {
		return a.ackApply(ctx, ws, env.ID, cfg.Rev, false, err.Error(), detectedCores())
	}
	err := a.cores.Apply(cfg)
	cores := detectedCores()
	if err != nil {
		return a.ackApply(ctx, ws, env.ID, cfg.Rev, false, err.Error(), cores)
	}
	// A missing field is an old panel. Do not clear relays it never knew about.
	if cfg.Forwards != nil && a.fwd != nil {
		if err := a.fwd.Apply(cfg.Forwards); err != nil {
			return a.ackApply(ctx, ws, env.ID, cfg.Rev, false, err.Error(), cores)
		}
	}
	a.revMu.Lock()
	a.lastRev = cfg.Rev
	a.revMu.Unlock()
	return a.ackApply(ctx, ws, env.ID, cfg.Rev, true, "", cores)
}

func (a *Agent) ackApply(ctx context.Context, ws *websocket.Conn, id, rev string, ok bool, errMsg string, cores ...[]string) error {
	ack := wsproto.ApplyAck{Rev: rev, OK: ok, Error: errMsg}
	if len(cores) > 0 {
		ack.Cores = cores[0]
	}
	p, _ := json.Marshal(ack)
	return a.writeEnv(ctx, ws, wsproto.Envelope{Type: wsproto.TypeApplyAck, ID: id, Payload: p})
}

func (a *Agent) writeEnv(ctx context.Context, ws *websocket.Conn, env wsproto.Envelope) error {
	b, err := json.Marshal(env)
	if err != nil {
		return err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return ws.Write(c, websocket.MessageText, b)
}

func readEnv(ctx context.Context, ws *websocket.Conn, d time.Duration) (wsproto.Envelope, error) {
	c, cancel := context.WithTimeout(ctx, d)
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
