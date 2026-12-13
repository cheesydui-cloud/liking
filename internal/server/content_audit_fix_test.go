package server

import (
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"liking/internal/corecfg"
	"liking/internal/db"
	"liking/internal/version"
)

// TestPanelInboundCount mirrors web/src/lib/status.js isPanelNode:
// port-forward profiles, traffic line_kind and user-owned inbounds
// are excluded from the dashboard's panel node total.
func TestPanelInboundCount(t *testing.T) {
	ins := []*db.Inbound{
		{Profile: "vless", LineKind: "direct"},
		{Profile: "vless", LineKind: "chain"},
		{Profile: "port-forward", LineKind: "direct"},
		{Profile: "vless", LineKind: "traffic"},
		{Profile: "vless", LineKind: "direct", OwnerUserID: 7},
		nil,
	}
	if got := panelInboundCount(ins); got != 2 {
		t.Fatalf("panelInboundCount = %d, want 2", got)
	}
	if got := panelInboundCount(nil); got != 0 {
		t.Fatalf("panelInboundCount(nil) = %d, want 0", got)
	}
}

// TestDecorateServersUpgradeVersionCompare: NeedsUpgrade must be a
// real version comparison against the panel version. An agent NEWER
// than the panel ("9.9.9" > panel) or equal must not be flagged; an
// older one must. Also covers the live flag: only a server with a
// fresh hub live sample gets live=true.
func TestDecorateServersUpgradeVersionCompare(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	hub := NewHub(d)
	s := &Server{DB: d, Hub: hub}
	mk := func(name, ver string, live bool) *db.Server {
		x := &db.Server{Name: name, Online: 1, AgentVer: ver}
		ac := &agentConn{serverID: int64(len(hub.conns)) + 1000}
		if live {
			ac.lastStatsAt = time.Now()
			ac.upBps, ac.downBps = 123, 456
		}
		x.ID = ac.serverID
		hub.conns[x.ID] = ac
		return x
	}
	newer := mk("newer", "9.9.9", false)
	equal := mk("equal", version.Version, false)
	older := mk("older", "0.1.0", true)
	list := []*db.Server{newer, equal, older}
	s.decorateServers(list)
	if newer.NeedsUpgrade {
		t.Fatalf("agent newer than panel must not need upgrade (agent %q panel %q)", newer.AgentVer, version.Version)
	}
	if equal.NeedsUpgrade {
		t.Fatalf("agent equal to panel must not need upgrade")
	}
	if !older.NeedsUpgrade {
		t.Fatalf("older agent must need upgrade")
	}
	if !older.NeedsReinstall {
		t.Fatalf("0.1.0 agent is below MinRemoteUpgrade, needs_reinstall expected")
	}
	if newer.Live || equal.Live {
		t.Fatalf("servers without a live sample must have live=false")
	}
	if !older.Live || older.NetUpBps != 123 || older.NetDownBps != 456 {
		t.Fatalf("live sample not surfaced: %+v", older)
	}
}

// TestProbeTodosDegradedToCarriesIDs: the latency-degraded to-do
// must land on /nodes?degraded=<hit ids, comma separated>; other
// to-dos keep their plain targets.
func TestProbeTodosDegradedToCarriesIDs(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := &Server{DB: d}
	now := time.Now().Unix()
	tok, err := db.RandomHex(8)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := db.CreateServer(d, "entry", "1.1.1.1", tok)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name string, port int) *db.Inbound {
		in, err := db.CreateInbound(d, &db.Inbound{
			ServerID: srv.ID, Name: name, Profile: "vless", Protocol: "vless",
			Network: "tcp", Security: "none", Core: "xray", Listen: "0.0.0.0",
			Port: port, Enabled: true, Settings: "{}", LineKind: "direct",
		})
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	n1 := mk("deg1", 21001)
	n2 := mk("deg2", 21002)
	for _, n := range []*db.Inbound{n1, n2} {
		for i := 0; i < 6; i++ {
			_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: n.ID, TS: now - 3600 + int64(i), OK: true, LatencyMS: 300})
			_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: n.ID, TS: now - 3*24*3600 + int64(i), OK: true, LatencyMS: 100})
		}
	}
	todos := s.probeTodosFresh()
	var lat *dashTodo
	for i := range todos {
		if todos[i].Key == "node_latency_degraded" {
			lat = &todos[i]
		}
	}
	if lat == nil || lat.Count != 2 {
		t.Fatalf("latency todo = %+v, want count 2", lat)
	}
	want := fmt.Sprintf("/nodes?degraded=%d,%d", n1.ID, n2.ID)
	if lat.To != want {
		t.Fatalf("latency todo To = %q, want %q", lat.To, want)
	}
}

// TestProbeInboundListenUDPNoSample: a failed TCP dial against a
// pure-UDP inbound (Hysteria2) must NOT record a down probe sample,
// while the caller still receives the failure in the result.
func TestProbeInboundListenUDPNoSample(t *testing.T) {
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
		ServerID: srv.ID, Name: "hy2", Profile: corecfg.ProfileHysteria2, Protocol: "hysteria2",
		Network: "udp", Security: "tls", Core: "singbox", Listen: "0.0.0.0",
		Port: 443, Enabled: true, LineKind: "direct", Settings: "{}",
	})
	if err != nil {
		t.Fatal(err)
	}
	in.ServerHost = "203.0.113.10"

	old := listenDialTimeout
	defer func() { listenDialTimeout = old }()
	listenDialTimeout = func(network, address string, timeout time.Duration) (net.Conn, error) {
		return nil, errors.New("connection refused")
	}
	res, err := s.probeInboundListen(in)
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Error != "connection refused" {
		t.Fatalf("manual caller must still see the dial failure: %+v", res)
	}
	states, err := db.LatestNodeStates(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 0 {
		t.Fatalf("pure-UDP inbound must not gain a fake down sample, got %+v", states)
	}
}
