package server

import (
	"testing"
	"time"

	"liking/internal/db"
)

func TestProbeTodosChainDownAndLatency(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := &Server{DB: d}
	now := time.Now().Unix()
	// NEW-03: probe targets must exist, so create the real entities
	// and probe against their IDs.
	tok, err := db.RandomHex(8)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := db.CreateServer(d, "entry", "1.1.1.1", tok)
	if err != nil {
		t.Fatal(err)
	}
	mkInbound := func(name string, port int) *db.Inbound {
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
	fw := &db.TrafficForward{Name: "chain5", Enabled: true, EntryServerID: srv.ID, EntryPort: 20001}
	if err := db.InsertTrafficForward(d, fw); err != nil {
		t.Fatal(err)
	}
	chainIn := mkInbound("chain6", 20002)
	node9 := mkInbound("node9", 20003)
	node10 := mkInbound("node10", 20004)
	// Traffic forward: hop 0 latest is down -> chain broken (one item).
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopTraffic, TargetID: fw.ID, HopIndex: 0, TS: now - 600, OK: true, LatencyMS: 10})
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopTraffic, TargetID: fw.ID, HopIndex: 0, TS: now - 60, OK: false, Err: "不通"})
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopTraffic, TargetID: fw.ID, HopIndex: 1, TS: now - 60, OK: false, Err: "不通"})
	// Inbound chain: latest hop up -> not broken.
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopInbound, TargetID: chainIn.ID, HopIndex: 0, TS: now - 60, OK: true, LatencyMS: 20})
	// Node 9: latency degraded (300ms last 24h vs 100ms baseline).
	for i := 0; i < 6; i++ {
		_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: node9.ID, TS: now - 3600 + int64(i), OK: true, LatencyMS: 300})
		_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: node9.ID, TS: now - 3*24*3600 + int64(i), OK: true, LatencyMS: 100})
	}
	// Node 10: only 2 recent samples -> below the minimum, must not fire.
	for i := 0; i < 2; i++ {
		_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: node10.ID, TS: now - 3600 + int64(i), OK: true, LatencyMS: 900})
		_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: node10.ID, TS: now - 3*24*3600 + int64(i), OK: true, LatencyMS: 100})
	}
	todos := s.probeTodos()
	var chain, lat *dashTodo
	for i := range todos {
		switch todos[i].Key {
		case "transit_chain_down":
			chain = &todos[i]
		case "node_latency_degraded":
			lat = &todos[i]
		}
	}
	if chain == nil || chain.Level != "p0" || chain.Count != 1 {
		t.Fatalf("chain todo = %+v, want p0 count 1", chain)
	}
	if lat == nil || lat.Level != "p2" || lat.Count != 1 {
		t.Fatalf("latency todo = %+v, want p2 count 1", lat)
	}
	merged := mergeTodos([]dashTodo{{Key: "user_expiring", Level: "p1", Count: 2}}, todos)
	if len(merged) != 3 || merged[0].Level != "p0" || merged[1].Level != "p1" || merged[2].Level != "p2" {
		t.Fatalf("merged order wrong: %+v", merged)
	}
}

// NEW-03: a chain whose latest down sample is older than the freshness
// bound, and targets that no longer exist, must not produce to-dos.
func TestProbeTodosStaleAndDeletedTargetsSkipped(t *testing.T) {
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
	fw := &db.TrafficForward{Name: "stale-chain", Enabled: true, EntryServerID: srv.ID, EntryPort: 20011}
	if err := db.InsertTrafficForward(d, fw); err != nil {
		t.Fatal(err)
	}
	// Existing chain, but its latest down sample is 3 days old: stale.
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopTraffic, TargetID: fw.ID, HopIndex: 0, TS: now - 3*24*3600, OK: false, Err: "不通"})
	// Fresh down sample for a target id that was never created (deleted).
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopTraffic, TargetID: 9999, HopIndex: 0, TS: now - 60, OK: false, Err: "不通"})
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopInbound, TargetID: 9998, HopIndex: 0, TS: now - 60, OK: false, Err: "不通"})
	// Degraded-latency history for a deleted node id.
	for i := 0; i < 6; i++ {
		_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: 9997, TS: now - 3600 + int64(i), OK: true, LatencyMS: 300})
		_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: 9997, TS: now - 3*24*3600 + int64(i), OK: true, LatencyMS: 100})
	}
	for _, td := range s.probeTodosFresh() {
		if td.Key == "transit_chain_down" || td.Key == "node_latency_degraded" {
			t.Fatalf("stale/deleted target produced a to-do: %+v", td)
		}
	}
	// Sanity: the same down sample, fresh and on the existing chain,
	// does fire.
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopTraffic, TargetID: fw.ID, HopIndex: 0, TS: now - 30, OK: false, Err: "不通"})
	found := false
	for _, td := range s.probeTodosFresh() {
		if td.Key == "transit_chain_down" && td.Count == 1 {
			found = true
		}
	}
	if !found {
		t.Fatal("fresh down sample on existing chain did not fire")
	}
}

// O-N2: probeTodos caches its result for the TTL; a second call inside
// the window must not re-run the queries even if the data changed.
func TestProbeTodosResultCache(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s := &Server{DB: d}
	first := s.probeTodos()
	if len(first) != 0 {
		t.Fatalf("empty DB produced to-dos: %+v", first)
	}
	now := time.Now().Unix()
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopTraffic, TargetID: 9999, HopIndex: 0, TS: now, OK: false})
	// Still the cached (empty) answer inside the TTL.
	if got := s.probeTodos(); len(got) != 0 {
		t.Fatalf("cache not honoured: %+v", got)
	}
	// After the TTL the fresh computation runs.
	s.probeTodosMu.Lock()
	s.probeTodosAt = time.Now().Add(-probeTodosTTL - time.Second)
	s.probeTodosMu.Unlock()
	_ = s.probeTodos() // must not panic; content depends on fresh rules
}
