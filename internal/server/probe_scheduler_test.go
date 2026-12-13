package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"liking/internal/corecfg"
	"liking/internal/db"
)

func TestProbeDue(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	if !probeDue(time.Time{}, 5*time.Minute, now) {
		t.Fatal("never run must be due")
	}
	if probeDue(now.Add(-4*time.Minute), 5*time.Minute, now) {
		t.Fatal("4m into a 5m interval must not be due")
	}
	if !probeDue(now.Add(-5*time.Minute), 5*time.Minute, now) {
		t.Fatal("exactly at the interval must be due")
	}
	if !probeDue(now.Add(-time.Hour), 5*time.Minute, now) {
		t.Fatal("long past the interval must be due")
	}
}

func TestClampProbeIntervalMin(t *testing.T) {
	for in, want := range map[int]int{-5: 1, 0: 1, 1: 1, 5: 5, 60: 60, 61: 60, 1000: 60} {
		if got := clampProbeIntervalMin(in); got != want {
			t.Fatalf("clamp(%d) = %d, want %d", in, got, want)
		}
		if got := probeIntervalSettingValue(in); got != strconv.Itoa(want) {
			t.Fatalf("settingValue(%d) = %q, want %q", in, got, strconv.Itoa(want))
		}
	}
}

func TestProbeSettingsDefaultsAndClamp(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if !probeAutoEnabledSetting(d) {
		t.Fatal("probe_auto_enabled must default to on")
	}
	if got := probeIntervalMinutesSetting(d); got != defaultProbeIntervalMin {
		t.Fatalf("default interval = %d, want %d", got, defaultProbeIntervalMin)
	}
	if err := db.SetSetting(d, settingProbeAutoEnabled, "false"); err != nil {
		t.Fatal(err)
	}
	if probeAutoEnabledSetting(d) {
		t.Fatal("probe_auto_enabled=false must read back off (settings cache write-through)")
	}
	for raw, want := range map[string]int{"0": 1, "120": 60, "7": 7, "abc": defaultProbeIntervalMin} {
		if err := db.SetSetting(d, settingProbeIntervalMin, raw); err != nil {
			t.Fatal(err)
		}
		if got := probeIntervalMinutesSetting(d); got != want {
			t.Fatalf("interval %q = %d, want %d", raw, got, want)
		}
	}
}

func TestProbeSettingsHTTPRoundTrip(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := &Server{DB: d}
	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/settings", bytes.NewReader([]byte(body)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.handlePutSettings(rec, req)
		return rec
	}
	if rec := put(`{"probe_auto_enabled":false,"probe_interval_min":500}`); rec.Code != http.StatusOK {
		t.Fatalf("put settings: %d %s", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	rec := httptest.NewRecorder()
	s.handleGetSettings(rec, req)
	var out struct {
		ProbeAutoEnabled bool `json:"probe_auto_enabled"`
		ProbeIntervalMin int  `json:"probe_interval_min"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.ProbeAutoEnabled {
		t.Fatal("probe_auto_enabled must round-trip false")
	}
	if out.ProbeIntervalMin != maxProbeIntervalMin {
		t.Fatalf("probe_interval_min = %d, want clamped %d", out.ProbeIntervalMin, maxProbeIntervalMin)
	}
}

func TestRecordOfflineSkipsOnlyOffline(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := &Server{DB: d}
	segs := []reachSeg{
		{Index: 0, Status: reachSkip, Error: reachOffline},
		{Index: 1, Status: reachSkip, Error: reachNeedAgent},
		{Index: 2, Status: reachSkip, Error: reachOffline},
		{Index: 3, Status: reachSkip, Error: reachNoAddr},
		{Index: 4, Status: reachUDP, Note: reachUDPNote},
		{Index: 5, Status: reachDown, Error: "不通"},
		{Index: 6, Status: reachUp, LatencyMS: 12},
	}
	if n := s.recordOfflineSkips(db.ProbeTargetHopInbound, 42, segs); n != 2 {
		t.Fatalf("recorded %d offline skips, want 2", n)
	}
	states, err := db.LatestHopStates(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 2 {
		t.Fatalf("hop states = %+v, want exactly the 2 offline samples", states)
	}
	for _, hs := range states {
		if hs.TargetID != 42 || hs.OK || hs.Err != reachOffline {
			t.Fatalf("state %+v", hs)
		}
		if hs.HopIndex != 0 && hs.HopIndex != 2 {
			t.Fatalf("unexpected hop index %d", hs.HopIndex)
		}
	}
}

// TestProbeScheduledNodeOfflineRecordsDown: an inbound on an instance
// with no agent connected must leave a down node sample (err
// nodeOfflineText), not stay sample-less.
func TestProbeScheduledNodeOfflineRecordsDown(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	srv, err := db.CreateServer(d, "入口", "203.0.113.10", "tokentokentoken1")
	if err != nil {
		t.Fatal(err)
	}
	in, err := db.CreateInbound(d, &db.Inbound{
		ServerID: srv.ID, Name: "node1", Profile: corecfg.ProfileVLESSReality, Protocol: "vless",
		Network: "tcp", Security: "reality", Core: "xray", Listen: "0.0.0.0",
		Port: 443, Enabled: true, LineKind: "direct", Settings: "{}",
	})
	if err != nil {
		t.Fatal(err)
	}
	tested, down := s.probeScheduledNode(in)
	if !tested || !down {
		t.Fatalf("tested=%v down=%v, want true/true", tested, down)
	}
	states, err := db.LatestNodeStates(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 || states[0].TargetID != in.ID || states[0].OK || states[0].Err != nodeOfflineText {
		t.Fatalf("node states %+v", states)
	}
}

// TestProbeInboundListenRecords: the extracted manual listen probe
// records up/down samples; a missing public host is an error with no
// sample (config gap, not a failure).
func TestProbeInboundListenRecords(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := &Server{DB: d}
	srv, err := db.CreateServer(d, "入口", "203.0.113.10", "tokentokentoken1")
	if err != nil {
		t.Fatal(err)
	}
	in, err := db.CreateInbound(d, &db.Inbound{
		ServerID: srv.ID, Name: "node1", Profile: corecfg.ProfileVLESSReality, Protocol: "vless",
		Network: "tcp", Security: "reality", Core: "xray", Listen: "0.0.0.0",
		Port: 8443, Enabled: true, LineKind: "direct", Settings: "{}",
	})
	if err != nil {
		t.Fatal(err)
	}
	in.ServerHost = "203.0.113.10"

	old := listenDialTimeout
	defer func() { listenDialTimeout = old }()
	listenDialTimeout = func(network, address string, timeout time.Duration) (net.Conn, error) {
		a, b := net.Pipe()
		_ = b.Close()
		return a, nil
	}
	res, err := s.probeInboundListen(in)
	if err != nil || !res.OK || res.LatencyMS < 1 {
		t.Fatalf("up probe: %+v err %v", res, err)
	}
	listenDialTimeout = func(network, address string, timeout time.Duration) (net.Conn, error) {
		return nil, errors.New("connection refused")
	}
	res, err = s.probeInboundListen(in)
	if err != nil || res.OK || res.Error != "connection refused" {
		t.Fatalf("down probe: %+v err %v", res, err)
	}
	states, err := db.LatestNodeStates(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 || states[0].OK || states[0].Err != "connection refused" {
		t.Fatalf("latest node state must be the down sample: %+v", states)
	}

	noHost := *in
	noHost.ServerHost = ""
	noHost.ConnectIP = ""
	if _, err := s.probeInboundListen(&noHost); !errors.Is(err, errListenNoHost) {
		t.Fatalf("no-host err = %v, want errListenNoHost", err)
	}
}

// TestProbeRoundFillsChainAndNodeStates runs one full round with every
// instance offline: the chain must gain a down hop sample via the
// offline补记 path and the node a down sample via the offline path —
// opening the pages after a round shows the breakage without a click.
func TestProbeRoundFillsChainAndNodeStates(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	entry, err := db.CreateServer(d, "入口", "203.0.113.10", "tokentokentoken1")
	if err != nil {
		t.Fatal(err)
	}
	landSrv, err := db.CreateServer(d, "落地", "203.0.113.30", "tokentokentoken3")
	if err != nil {
		t.Fatal(err)
	}
	land, err := db.CreateInbound(d, &db.Inbound{
		ServerID: landSrv.ID, Name: "home", Profile: corecfg.ProfileVLESSReality, Protocol: "vless",
		Network: "tcp", Security: "reality", Core: "xray", Listen: "0.0.0.0",
		Port: 8443, Enabled: true, LineKind: "direct", Settings: "{}",
	})
	if err != nil {
		t.Fatal(err)
	}
	chain, err := db.CreateInbound(d, &db.Inbound{
		ServerID: entry.ID, Name: "chain", Profile: corecfg.ProfileVLESSReality, Protocol: "vless",
		Network: "tcp", Security: "reality", Core: "xray", Listen: "0.0.0.0",
		Port: 18443, Enabled: true, LineKind: "chain", ExitInboundID: &land.ID, Settings: "{}",
	})
	if err != nil {
		t.Fatal(err)
	}

	s.runProbeRound()

	hops, err := db.LatestHopStates(d)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, hs := range hops {
		if hs.TargetType == db.ProbeTargetHopInbound && hs.TargetID == chain.ID && !hs.OK && hs.Err == reachOffline {
			found = true
		}
	}
	if !found {
		t.Fatalf("chain offline down sample missing: %+v", hops)
	}
	nodes, err := db.LatestNodeStates(d)
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, ns := range nodes {
		if ns.TargetID == chain.ID && !ns.OK && ns.Err == nodeOfflineText {
			found = true
		}
	}
	if !found {
		t.Fatalf("node offline down sample missing: %+v", nodes)
	}
}

// TestCollectNodeJobsExclusions pins the node-batch coverage rules:
// port-forwards are hop targets, WireGuard records no samples
// (NEW-07), pure-UDP nodes (Hysteria2, Mieru UDP transport) must not
// be TCP-dialed into false downs, and disabled nodes are not probed.
// A Mieru node in TCP transport mode stays in.
func TestCollectNodeJobsExclusions(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := &Server{DB: d}
	srv, err := db.CreateServer(d, "入口", "203.0.113.10", "tokentokentoken1")
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name, profile string, port int, enabled bool, settings string) *db.Inbound {
		in, err := db.CreateInbound(d, &db.Inbound{
			ServerID: srv.ID, Name: name, Profile: profile, Protocol: "vless",
			Network: "tcp", Security: "none", Core: "xray", Listen: "0.0.0.0",
			Port: port, Enabled: enabled, LineKind: "direct", Settings: settings,
		})
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	node := mk("node", corecfg.ProfileVLESSReality, 443, true, "{}")
	_ = mk("pipe", corecfg.ProfilePortForward, 8443, true, "{}")
	_ = mk("wg", corecfg.ProfileWireGuard, 9443, true, "{}")
	_ = mk("hy2", corecfg.ProfileHysteria2, 10443, true, "{}")
	_ = mk("mieru-udp", corecfg.ProfileMieru, 11443, true, `{"transport":"UDP"}`)
	mieruTCP := mk("mieru-tcp", corecfg.ProfileMieru, 12443, true, `{"transport":"TCP"}`)
	_ = mk("off", corecfg.ProfileVLESSReality, 13443, false, "{}")
	jobs := s.collectNodeJobs()
	got := map[int64]bool{}
	for _, j := range jobs {
		got[j.ID] = true
	}
	if len(jobs) != 2 || !got[node.ID] || !got[mieruTCP.ID] {
		t.Fatalf("node jobs %+v, want only plain node + mieru-tcp", jobs)
	}
}

// TestProbeScheduledNodeSkipsUDPAndDisabled: even with the instance
// offline (the path that records a down sample), a Hysteria2 node, a
// Mieru-UDP node and a disabled node must produce NO sample — a TCP
// dial cannot judge a UDP listener, and a disabled node is off.
func TestProbeScheduledNodeSkipsUDPAndDisabled(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	srv, err := db.CreateServer(d, "入口", "203.0.113.10", "tokentokentoken1")
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name, profile string, port int, enabled bool, settings string) *db.Inbound {
		in, err := db.CreateInbound(d, &db.Inbound{
			ServerID: srv.ID, Name: name, Profile: profile, Protocol: "vless",
			Network: "tcp", Security: "none", Core: "xray", Listen: "0.0.0.0",
			Port: port, Enabled: enabled, LineKind: "direct", Settings: settings,
		})
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	for _, in := range []*db.Inbound{
		mk("hy2", corecfg.ProfileHysteria2, 443, true, "{}"),
		mk("mieru-udp", corecfg.ProfileMieru, 8443, true, `{"transport":"UDP"}`),
		mk("off", corecfg.ProfileVLESSReality, 9443, false, "{}"),
	} {
		if tested, down := s.probeScheduledNode(in); tested || down {
			t.Fatalf("%s: tested=%v down=%v, want skipped", in.Name, tested, down)
		}
	}
	states, err := db.LatestNodeStates(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 0 {
		t.Fatalf("no samples may be recorded for UDP/disabled nodes, got %+v", states)
	}
}

func TestStatusEndpointsShape(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := &Server{DB: d}
	now := time.Now().Unix()
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopInbound, TargetID: 7, HopIndex: 1, TS: now, OK: false, Err: "不通"})
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: 9, TS: now, OK: true, LatencyMS: 23})

	rec := httptest.NewRecorder()
	s.handleTransitStatus(rec, httptest.NewRequest(http.MethodGet, "/api/transit-status", nil))
	var tsOut struct {
		Items []struct {
			TargetType string `json:"target_type"`
			TargetID   int64  `json:"target_id"`
			HopIndex   int    `json:"hop_index"`
			OK         bool   `json:"ok"`
			TS         int64  `json:"ts"`
			Err        string `json:"err"`
		} `json:"items"`
		GeneratedAt int64 `json:"generated_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tsOut); err != nil {
		t.Fatal(err)
	}
	if len(tsOut.Items) != 1 || tsOut.Items[0].TargetID != 7 || tsOut.Items[0].HopIndex != 1 || tsOut.Items[0].OK || tsOut.GeneratedAt == 0 {
		t.Fatalf("transit-status %+v", tsOut)
	}

	rec = httptest.NewRecorder()
	s.handleNodeStatus(rec, httptest.NewRequest(http.MethodGet, "/api/node-status", nil))
	var nsOut struct {
		Items []struct {
			TargetID  int64  `json:"target_id"`
			OK        bool   `json:"ok"`
			LatencyMS int64  `json:"latency_ms"`
			TS        int64  `json:"ts"`
			Err       string `json:"err"`
		} `json:"items"`
		GeneratedAt int64 `json:"generated_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &nsOut); err != nil {
		t.Fatal(err)
	}
	if len(nsOut.Items) != 1 || nsOut.Items[0].TargetID != 9 || !nsOut.Items[0].OK || nsOut.Items[0].LatencyMS != 23 || nsOut.GeneratedAt == 0 {
		t.Fatalf("node-status %+v", nsOut)
	}
}
