package db

import (
	"testing"
	"time"
)

// NEW-02 regression: rollup avg_ms is a mean over successful samples,
// so availability must weight hours by ok_count. Audit example —
// hour A: 100 ok x 10ms; hour B: 1 ok x 1000ms + 99 failures. The true
// mean is (100*10 + 1000)/101 ≈ 19.8ms; weighting by total gave 505ms.
func TestProbeAvailabilitiesAvgWeightedByOKCount(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().Unix()
	hourA := now - now%3600 - 2*3600
	hourB := now - now%3600 - 3600
	for i := 0; i < 100; i++ {
		if err := InsertProbeResult(d, ProbeSample{TargetType: ProbeTargetNode, TargetID: 42, TS: hourA + int64(i), OK: true, LatencyMS: 10}); err != nil {
			t.Fatal(err)
		}
	}
	if err := InsertProbeResult(d, ProbeSample{TargetType: ProbeTargetNode, TargetID: 42, TS: hourB, OK: true, LatencyMS: 1000}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 99; i++ {
		if err := InsertProbeResult(d, ProbeSample{TargetType: ProbeTargetNode, TargetID: 42, TS: hourB + 1 + int64(i), OK: false, Err: "不通"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := RollupProbeHour(d, hourA); err != nil {
		t.Fatal(err)
	}
	if err := RollupProbeHour(d, hourB); err != nil {
		t.Fatal(err)
	}
	avs, err := ProbeAvailabilities(d, 24)
	if err != nil {
		t.Fatal(err)
	}
	var got *ProbeAvailability
	for i := range avs {
		if avs[i].TargetType == ProbeTargetNode && avs[i].TargetID == 42 {
			got = &avs[i]
		}
	}
	if got == nil {
		t.Fatal("availability missing node 42")
	}
	if got.OK != 101 || got.Total != 200 {
		t.Fatalf("counts = ok %d total %d, want 101/200", got.OK, got.Total)
	}
	want := 2000.0 / 101.0 // ≈19.8ms
	if diff := got.AvgMS - want; diff > 0.01 || diff < -0.01 {
		t.Fatalf("avg_ms = %v, want ≈%v (ok-count weighted)", got.AvgMS, want)
	}
}

func TestPipelineProbeRollupCleanup(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().Unix()
	hourAgo := now - now%3600 - 3600 // a completed hour
	// 4 samples in the completed hour: 3 ok (10,20,30ms), 1 down.
	for i, s := range []ProbeSample{
		{TargetType: ProbeTargetNode, TargetID: 7, TS: hourAgo + 60, OK: true, LatencyMS: 10},
		{TargetType: ProbeTargetNode, TargetID: 7, TS: hourAgo + 120, OK: true, LatencyMS: 20},
		{TargetType: ProbeTargetNode, TargetID: 7, TS: hourAgo + 180, OK: true, LatencyMS: 30},
		{TargetType: ProbeTargetNode, TargetID: 7, TS: hourAgo + 240, OK: false, Err: "不通"},
	} {
		_ = i
		if err := InsertProbeResult(d, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := RollupProbeHour(d, hourAgo); err != nil {
		t.Fatal(err)
	}
	var okc, tot, p95 int64
	var avg float64
	err = d.QueryRow(`SELECT ok_count, total, avg_ms, p95_ms FROM probe_rollup_hour
		WHERE target_type='node' AND target_id=7 AND hour=?`, hourAgo).Scan(&okc, &tot, &avg, &p95)
	if err != nil {
		t.Fatal(err)
	}
	if okc != 3 || tot != 4 || avg != 20 || p95 != 30 {
		t.Fatalf("rollup = ok %d total %d avg %v p95 %d, want 3/4/20/30", okc, tot, avg, p95)
	}
	// Idempotent: a second rollup must not change the numbers.
	if err := RollupProbeHour(d, hourAgo); err != nil {
		t.Fatal(err)
	}
	// Availability over 24h must see the rolled hour (plus nothing else).
	avs, err := ProbeAvailabilities(d, 24)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range avs {
		if a.TargetType == ProbeTargetNode && a.TargetID == 7 {
			found = true
			if a.OK != 3 || a.Total != 4 || a.AvailPct != 75 {
				t.Fatalf("availability = %+v, want ok3 total4 75%%", a)
			}
		}
	}
	if !found {
		t.Fatal("availability missing node 7")
	}
	// Retention: an 8-day-old raw row is removed by cleanup, rollup stays.
	old := now - 8*24*3600
	if err := InsertProbeResult(d, ProbeSample{TargetType: ProbeTargetNode, TargetID: 7, TS: old, OK: true, LatencyMS: 5}); err != nil {
		t.Fatal(err)
	}
	if err := CleanupPipeline(d); err != nil {
		t.Fatal(err)
	}
	var rawCount int
	if err := d.QueryRow(`SELECT COUNT(*) FROM probe_results WHERE ts < ?`, now-7*24*3600).Scan(&rawCount); err != nil {
		t.Fatal(err)
	}
	if rawCount != 0 {
		t.Fatalf("raw rows older than 7d remain: %d", rawCount)
	}
	var rollCount int
	if err := d.QueryRow(`SELECT COUNT(*) FROM probe_rollup_hour WHERE target_id=7`).Scan(&rollCount); err != nil {
		t.Fatal(err)
	}
	if rollCount == 0 {
		t.Fatal("rollup rows were wrongly pruned")
	}
}

func TestPipelineServerMetrics(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().Unix()
	min := now - now%60
	cpu := 42.5
	mem := 61.0
	if err := InsertServerMetric(d, ServerMetric{ServerID: 3, TSMin: min, CPUPct: &cpu, MemPct: &mem, UpBps: 100, DownBps: 200}); err != nil {
		t.Fatal(err)
	}
	// Same-minute upsert refreshes values; old-agent row keeps CPU NULL.
	cpu2 := 50.0
	if err := InsertServerMetric(d, ServerMetric{ServerID: 3, TSMin: min + 30, CPUPct: &cpu2, MemPct: &mem, UpBps: 300, DownBps: 400}); err != nil {
		t.Fatal(err)
	}
	if err := InsertServerMetric(d, ServerMetric{ServerID: 4, TSMin: min, MemPct: &mem}); err != nil {
		t.Fatal(err)
	}
	rows, err := ServerMetrics(d, 3, min-60)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("server 3 rows = %d, want 1 (same-minute upsert)", len(rows))
	}
	if rows[0].CPUPct == nil || *rows[0].CPUPct != 50 || rows[0].UpBps != 300 {
		t.Fatalf("row = %+v, want cpu 50 up 300", rows[0])
	}
	rows4, err := ServerMetrics(d, 4, min-60)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows4) != 1 || rows4[0].CPUPct != nil {
		t.Fatalf("old-agent row = %+v, want cpu NULL", rows4)
	}
	// Latency averages for the degradation rule.
	for i := 0; i < 6; i++ {
		_ = InsertProbeResult(d, ProbeSample{TargetType: ProbeTargetNode, TargetID: 9, TS: now - 3600 + int64(i), OK: true, LatencyMS: 300})
		_ = InsertProbeResult(d, ProbeSample{TargetType: ProbeTargetNode, TargetID: 9, TS: now - 3*24*3600 + int64(i), OK: true, LatencyMS: 100})
	}
	avg24, n24, err := ProbeLatencyAvg(d, ProbeTargetNode, 9, now-24*3600, now)
	if err != nil || n24 != 6 || avg24 != 300 {
		t.Fatalf("avg24 = %v n %d err %v", avg24, n24, err)
	}
	base, nBase, err := ProbeLatencyAvg(d, ProbeTargetNode, 9, now-8*24*3600, now-24*3600)
	if err != nil || nBase != 6 || base != 100 {
		t.Fatalf("base = %v n %d err %v", base, nBase, err)
	}
}
