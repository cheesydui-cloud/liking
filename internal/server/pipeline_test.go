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
	// Traffic forward 5: hop 0 latest is down -> chain broken (one item).
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopTraffic, TargetID: 5, HopIndex: 0, TS: now - 600, OK: true, LatencyMS: 10})
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopTraffic, TargetID: 5, HopIndex: 0, TS: now - 60, OK: false, Err: "不通"})
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopTraffic, TargetID: 5, HopIndex: 1, TS: now - 60, OK: false, Err: "不通"})
	// Inbound chain 6: latest hop up -> not broken.
	_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetHopInbound, TargetID: 6, HopIndex: 0, TS: now - 60, OK: true, LatencyMS: 20})
	// Node 9: latency degraded (300ms last 24h vs 100ms baseline).
	for i := 0; i < 6; i++ {
		_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: 9, TS: now - 3600 + int64(i), OK: true, LatencyMS: 300})
		_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: 9, TS: now - 3*24*3600 + int64(i), OK: true, LatencyMS: 100})
	}
	// Node 10: only 2 recent samples -> below the minimum, must not fire.
	for i := 0; i < 2; i++ {
		_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: 10, TS: now - 3600 + int64(i), OK: true, LatencyMS: 900})
		_ = db.InsertProbeResult(d, db.ProbeSample{TargetType: db.ProbeTargetNode, TargetID: 10, TS: now - 3*24*3600 + int64(i), OK: true, LatencyMS: 100})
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
