package server

import (
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"liking/internal/corecfg"
	"liking/internal/db"
	"liking/internal/wsproto"
)

type probeReq struct {
	ServerID int64  `json:"server_id"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	URI      string `json:"uri"`
}

func (s *Server) handleParseURI(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URI string `json:"uri"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	t, err := corecfg.ParseShareURI(req.URI)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	jsonOK(w, map[string]any{"ok": true, "target": t.Preview()})
}

func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request) {
	var req probeReq
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	host := strings.TrimSpace(req.Host)
	port := req.Port
	if strings.TrimSpace(req.URI) != "" {
		t, err := corecfg.ParseShareURI(req.URI)
		if err != nil {
			jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		host, port = t.Host, t.Port
	}
	s.runProbe(w, req.ServerID, host, port, nil)
}

// probeTarget identifies a stable probe target for stage-3 persistence.
// A nil target means the probe was ad-hoc (typed host/port) and is not
// recorded — there is no durable object to attach history to.
type probeTarget struct {
	typ string
	id  int64
}

var listenDialTimeout = func(network, address string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout(network, address, timeout)
}

var (
	errListenNoHost  = simpleError("没有公开地址")
	errListenBadPort = simpleError("端口无效")
)

// listenProbeResult is the outcome of one panel-side listen dial.
type listenProbeResult struct {
	OK        bool
	Host      string
	Port      int
	LatencyMS int64
	Error     string
}

// probeInboundListen dials the inbound's public listen address from
// the panel side (4s timeout, as the manual probe always did) and
// records the outcome as a node probe sample. Shared by the manual
// HTTP handler and the automatic probe scheduler.
//
// WireGuard inbounds are NOT handled here: probeWireGuardListen
// answers over HTTP directly and — by design (NEW-07) — records no
// probe sample, so there is nothing for a caller to reuse.
func (s *Server) probeInboundListen(in *db.Inbound) (listenProbeResult, error) {
	host := corecfg.ShareHost(in)
	port := in.Port
	res := listenProbeResult{Host: host, Port: port}
	if host == "" {
		return res, errListenNoHost
	}
	if port < 1 || port > 65535 {
		return res, errListenBadPort
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	start := time.Now()
	conn, err := listenDialTimeout("tcp", addr, 4*time.Second)
	if err != nil {
		msg := "不通"
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			msg = "超时"
		} else if strings.TrimSpace(err.Error()) != "" {
			msg = err.Error()
		}
		res.Error = msg
		// Pure-UDP inbounds (Hysteria2, Mieru-UDP) have no TCP
		// listener, so a failed TCP dial proves nothing: the
		// automatic scheduler skips them entirely, and the manual
		// path must not record a fake down sample either. The
		// caller still gets res.Error for its HTTP response.
		if inboundReachProto(in) != "udp" {
			s.recordProbe(db.ProbeTargetNode, in.ID, 0, false, 0, msg)
		}
		return res, nil
	}
	_ = conn.Close()
	ms := time.Since(start).Milliseconds()
	if ms < 1 {
		ms = 1
	}
	res.OK = true
	res.LatencyMS = ms
	s.recordProbe(db.ProbeTargetNode, in.ID, 0, true, ms, "")
	return res, nil
}

func (s *Server) handleListenProbe(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := db.GetInbound(s.DB, id)
	if err != nil || in == nil {
		jsonErr(w, http.StatusNotFound, "入站不存在")
		return
	}
	if in.Profile == corecfg.ProfileTailscale {
		jsonErr(w, http.StatusBadRequest, "Tailscale 节点不做手动探测，状态看节点列表的状态同步")
		return
	}
	host := corecfg.ShareHost(in)
	port := in.Port
	if host == "" {
		jsonErr(w, http.StatusBadRequest, "没有公开地址")
		return
	}
	if port < 1 || port > 65535 {
		jsonErr(w, http.StatusBadRequest, "端口无效")
		return
	}
	if in.Profile == corecfg.ProfileWireGuard {
		s.probeWireGuardListen(w, in, host, port)
		return
	}
	res, err := s.probeInboundListen(in)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	out := map[string]any{
		"ok":   res.OK,
		"host": res.Host,
		"port": res.Port,
	}
	if res.OK {
		out["latency_ms"] = res.LatencyMS
	} else {
		out["error"] = res.Error
	}
	jsonOK(w, out)
}

// wgProbeExchange sends one datagram and returns the first reply.
// UDP dial itself does not prove the port is open.
var wgProbeExchange = func(addr string, payload []byte, timeout time.Duration) ([]byte, error) {
	conn, err := net.Dial("udp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	if _, err := conn.Write(payload); err != nil {
		return nil, err
	}
	buf := make([]byte, 256)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

func (s *Server) probeWireGuardListen(w http.ResponseWriter, in *db.Inbound, host string, port int) {
	out := map[string]any{
		"ok":   false,
		"host": host,
		"port": port,
	}
	st := corecfg.ParseSettings(in.Settings)
	priv := strings.TrimSpace(st.String("probe_private_key"))
	pub := strings.TrimSpace(st.String("public_key"))
	if priv == "" || pub == "" {
		out["error"] = "探测密钥还没生成"
		jsonOK(w, out)
		return
	}
	payload, err := corecfg.WireGuardInitiation(priv, pub)
	if err != nil {
		out["error"] = "探测失败"
		jsonOK(w, out)
		return
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	start := time.Now()
	resp, udpErr := wgProbeExchange(addr, payload, 3*time.Second)
	if udpErr == nil && corecfg.WireGuardReplyOK(resp) {
		writeListenProbeOK(w, out, time.Since(start))
		return
	}
	// This provider drops the panel's UDP before it reaches the socket.
	// The delay listener accepts TCP on the same public port.
	if d, ok := dialListenOK(addr, 3*time.Second); ok {
		writeListenProbeOK(w, out, d)
		return
	}
	// Public packets from the panel can still be filtered. The agent is
	// already connected and can confirm the listener on the machine.
	if in != nil {
		if d, ok := wgLocalListenProbe(s, in.ServerID, port); ok {
			writeListenProbeOK(w, out, d)
			return
		}
	}
	msg := "不通"
	if ne, ok := udpErr.(net.Error); ok && ne.Timeout() {
		msg = "超时"
	} else if udpErr != nil && strings.TrimSpace(udpErr.Error()) != "" {
		msg = udpErr.Error()
	}
	out["error"] = msg
	jsonOK(w, out)
}

func writeListenProbeOK(w http.ResponseWriter, out map[string]any, d time.Duration) {
	ms := d.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	out["ok"] = true
	out["latency_ms"] = ms
	jsonOK(w, out)
}

func dialListenOK(addr string, timeout time.Duration) (time.Duration, bool) {
	start := time.Now()
	conn, err := listenDialTimeout("tcp", addr, timeout)
	if err != nil {
		return 0, false
	}
	_ = conn.Close()
	return time.Since(start), true
}

// wgLocalListenProbe asks the online agent to TCP-dial its own delay listener.
// It does not bill anything and does not open a new public path.
var wgLocalListenProbe = func(s *Server, serverID int64, port int) (time.Duration, bool) {
	if s == nil || s.Hub == nil || serverID == 0 || port < 1 || port > 65535 {
		return 0, false
	}
	if !s.Hub.IsOnline(serverID) || !s.Hub.HasCap(serverID, wsproto.CapProbe) {
		return 0, false
	}
	raw, err := s.Hub.SendRPC(serverID, wsproto.TypeProbe, wsproto.Probe{Host: "127.0.0.1", Port: port}, 4*time.Second)
	if err != nil {
		return 0, false
	}
	var ack wsproto.ProbeAck
	if json.Unmarshal(raw, &ack) != nil || !ack.OK {
		return 0, false
	}
	ms := ack.LatencyMS
	if ms < 1 {
		ms = 1
	}
	return time.Duration(ms) * time.Millisecond, true
}

func (s *Server) handleInboundProbe(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := db.GetInbound(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "入站不存在")
		return
	}
	host, port, err := probeDialTarget(s.DB, in)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.runProbe(w, in.ServerID, host, port, &probeTarget{typ: db.ProbeTargetNode, id: in.ID})
}

func probeDialTarget(d *sql.DB, in *db.Inbound) (string, int, error) {
	if in == nil {
		return "", 0, errNoProbeTarget
	}
	if in.Profile == corecfg.ProfilePortForward {
		st := corecfg.ParseSettings(in.Settings)
		host := strings.TrimSpace(st.String("dest_host"))
		port := st.Int("dest_port", 0)
		if host == "" || port < 1 {
			return "", 0, errNoProbeTarget
		}
		return host, port, nil
	}
	if strings.TrimSpace(in.ExitURI) != "" {
		t, err := corecfg.ParseShareURI(in.ExitURI)
		if err != nil {
			return "", 0, err
		}
		return t.Host, t.Port, nil
	}
	if in.LineKind != "chain" || in.ExitInboundID == nil || *in.ExitInboundID == 0 {
		return "", 0, errNoProbeTarget
	}
	land, err := db.GetInbound(d, *in.ExitInboundID)
	if err != nil || land == nil {
		return "", 0, errLandingGone
	}
	host := corecfg.ShareHost(land)
	if host == "" {
		return "", 0, errLandingNoHost
	}
	if land.Port < 1 {
		return "", 0, errNoProbeTarget
	}
	return host, land.Port, nil
}

var (
	errNoProbeTarget = simpleError("只有链式和端口中转可以探测")
	errLandingGone   = simpleError("落地节点不存在")
	errLandingNoHost = simpleError("落地节点没有公开地址")
)

func parseDestAddr(s string) (string, int, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", 0, false
	}
	if host, portStr, err := net.SplitHostPort(s); err == nil {
		port, err := strconv.Atoi(portStr)
		if err != nil || host == "" || port < 1 || port > 65535 {
			return "", 0, false
		}
		return host, port, true
	}
	if strings.Contains(s, ":") {
		return "", 0, false
	}
	return s, 443, true
}

func (s *Server) handleDestProbe(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	var req struct {
		Dests []string `json:"dests"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	dests := make([]string, 0, len(req.Dests))
	seen := map[string]struct{}{}
	for _, raw := range req.Dests {
		d := strings.TrimSpace(raw)
		if d == "" {
			continue
		}
		if _, ok := seen[d]; ok {
			continue
		}
		seen[d] = struct{}{}
		dests = append(dests, d)
		if len(dests) >= 24 {
			break
		}
	}
	if len(dests) == 0 {
		jsonErr(w, http.StatusBadRequest, "请提供伪装目标")
		return
	}
	if !s.Hub.IsOnline(id) {
		jsonErr(w, http.StatusBadRequest, "入口 Agent 不在线")
		return
	}
	if !s.Hub.HasCap(id, wsproto.CapProbe) {
		jsonErrExtra(w, http.StatusBadRequest, "该 Agent 还不支持延迟探测。请先一键升级 Agent。", map[string]any{"code": "agent_too_old"})
		return
	}

	type row struct {
		Dest      string `json:"dest"`
		Host      string `json:"host,omitempty"`
		Port      int    `json:"port,omitempty"`
		OK        bool   `json:"ok"`
		LatencyMS int64  `json:"latency_ms,omitempty"`
		Error     string `json:"error,omitempty"`
	}
	out := make([]row, len(dests))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, dest := range dests {
		wg.Add(1)
		go func(i int, dest string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			host, port, ok := parseDestAddr(dest)
			if !ok {
				out[i] = row{Dest: dest, Error: "无效"}
				return
			}
			raw, err := s.Hub.SendRPC(id, wsproto.TypeProbe, wsproto.Probe{Host: host, Port: port}, 6*time.Second)
			if err != nil {
				out[i] = row{Dest: dest, Host: host, Port: port, Error: err.Error()}
				return
			}
			var ack wsproto.ProbeAck
			_ = json.Unmarshal(raw, &ack)
			item := row{Dest: dest, Host: host, Port: port, OK: ack.OK, LatencyMS: ack.LatencyMS}
			if !ack.OK {
				msg := strings.TrimSpace(ack.Error)
				if msg == "" {
					msg = "timeout"
				}
				item.Error = msg
			}
			out[i] = item
		}(i, dest)
	}
	wg.Wait()
	jsonOK(w, map[string]any{"results": out})
}

func (s *Server) runProbe(w http.ResponseWriter, serverID int64, host string, port int, target *probeTarget) {
	host = strings.TrimSpace(host)
	if serverID == 0 {
		jsonErr(w, http.StatusBadRequest, "请选择入口实例")
		return
	}
	if host == "" || port < 1 || port > 65535 {
		jsonErr(w, http.StatusBadRequest, "主机或端口无效")
		return
	}
	if !s.Hub.IsOnline(serverID) {
		jsonErr(w, http.StatusBadRequest, "入口 Agent 不在线")
		return
	}
	if !s.Hub.HasCap(serverID, wsproto.CapProbe) {
		jsonErrExtra(w, http.StatusBadRequest, "该 Agent 还不支持延迟探测。请先一键升级 Agent。", map[string]any{"code": "agent_too_old"})
		return
	}
	raw, err := s.Hub.SendRPC(serverID, wsproto.TypeProbe, wsproto.Probe{Host: host, Port: port}, 8*time.Second)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var ack wsproto.ProbeAck
	_ = json.Unmarshal(raw, &ack)
	out := map[string]any{
		"ok":         ack.OK,
		"host":       host,
		"port":       port,
		"latency_ms": ack.LatencyMS,
	}
	errText := ""
	if !ack.OK {
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			msg = "探测失败"
		}
		out["error"] = msg
		errText = msg
	}
	if target != nil {
		s.recordProbe(target.typ, target.id, 0, ack.OK, ack.LatencyMS, errText)
	}
	jsonOK(w, out)
}
