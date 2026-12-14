package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"liking/internal/wsproto"
)

const singboxStatsCfg = `{"experimental":{"v2ray_api":{"listen":"127.0.0.1:60191","stats":{"enabled":true}}}}`

func fakeV2RayUp(t *testing.T, cur *int64) func() {
	t.Helper()
	old := queryV2RayStatsFn
	queryV2RayStatsFn = func(ctx context.Context, addr string) ([]statRow, error) {
		return []statRow{
			{Name: "user>>>u1.i2>>>traffic>>>uplink", Value: *cur},
			{Name: "user>>>u1.i2>>>traffic>>>downlink", Value: *cur / 2},
		}, nil
	}
	return func() { queryV2RayStatsFn = old }
}

func sampleFor(samples []wsproto.Sample, email string) (bytePair, bool) {
	for _, s := range samples {
		if s.Email == email {
			return bytePair{up: s.Up, down: s.Down}, true
		}
	}
	return bytePair{}, false
}

// T-02, audit drill B: cursors used to live only in memory, so an
// agent restart re-baselined and dropped the whole down interval
// (real 1400, billed 400). With persisted cursors the restart bills
// the full 1400: baseline 1000 -> 1600 (+600, committed) -> agent
// dies while the core climbs to 2600 -> restart -> +1000 -> 3000
// -> +400.
func TestCursorPersistenceAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	var cur int64 = 1000
	defer fakeV2RayUp(t, &cur)()

	c1 := NewCores(dir)
	c1.last["singbox"] = []byte(singboxStatsCfg)
	if got := c1.Collect(); len(got) != 0 {
		t.Fatalf("baseline billed %+v", got)
	}
	cur = 1600
	got := c1.Collect()
	if p, ok := sampleFor(got, "u1.i2"); !ok || p.up != 600 || p.down != 300 {
		t.Fatalf("pre-restart delta %+v ok=%v", p, ok)
	}
	c1.Close()

	// The state file must exist and carry the committed cursor.
	if _, err := os.Stat(filepath.Join(dir, statsStateFile)); err != nil {
		t.Fatalf("stats state not persisted: %v", err)
	}

	cur = 2600 // core kept counting while the agent was down
	c2 := NewCores(dir)
	defer c2.Close()
	c2.last["singbox"] = []byte(singboxStatsCfg)
	got = c2.Collect()
	if p, ok := sampleFor(got, "u1.i2"); !ok || p.up != 1000 || p.down != 500 {
		t.Fatalf("post-restart delta = %+v ok=%v, want 1000/500 (down interval billed)", p, ok)
	}
	cur = 3000
	got = c2.Collect()
	if p, ok := sampleFor(got, "u1.i2"); !ok || p.up != 400 || p.down != 200 {
		t.Fatalf("steady delta %+v ok=%v", p, ok)
	}
}

// T-01 x T-02: a frame that was collected and registered but whose
// process died before the ack must be recovered verbatim by the next
// process (same frame ID, same samples), and resolving it as
// committed must apply its pending cursors so the interval is not
// collected a second time.
func TestPendingFrameRecoveryAfterCrash(t *testing.T) {
	dir := t.TempDir()
	var cur int64 = 1000
	defer fakeV2RayUp(t, &cur)()

	c1 := NewCores(dir)
	c1.last["singbox"] = []byte(singboxStatsCfg)
	if got := c1.Collect(); len(got) != 0 {
		t.Fatalf("baseline billed %+v", got)
	}
	cur = 1600
	samples, session := c1.BeginCollect()
	if p, ok := sampleFor(samples, "u1.i2"); !ok || p.up != 600 {
		t.Fatalf("frame samples %+v ok=%v", p, ok)
	}
	frameID := c1.RegisterPendingFrame(samples)
	if frameID == "" {
		t.Fatal("empty frame id")
	}
	// Process dies here: the session is never settled.
	_ = session
	c1.Close()

	c2 := NewCores(dir)
	defer c2.Close()
	id, recSamples, ok := c2.RecoveredFrame()
	if !ok || id != frameID {
		t.Fatalf("recovered id %q ok=%v, want %q", id, ok, frameID)
	}
	if p, ok := sampleFor(recSamples, "u1.i2"); !ok || p.up != 600 || p.down != 300 {
		t.Fatalf("recovered samples %+v ok=%v", p, ok)
	}
	c2.ResolveRecoveredFrame(true)
	if _, _, ok := c2.RecoveredFrame(); ok {
		t.Fatal("recovered frame should be cleared after resolve")
	}
	// Cursors advanced to the frame's snapshot: the same interval
	// must not bill again; only growth past 1600 counts.
	c2.last["singbox"] = []byte(singboxStatsCfg)
	cur = 1900
	got := c2.Collect()
	if p, ok := sampleFor(got, "u1.i2"); !ok || p.up != 300 || p.down != 150 {
		t.Fatalf("post-recovery delta %+v ok=%v, want 300/150", p, ok)
	}
}

// A discarded recovered frame (panel explicitly said "not persisted")
// leaves the cursors un-advanced, so the interval is re-collected in
// full — no loss, and no double-bill because the panel never landed it.
func TestRecoveredFrameDiscardRecollects(t *testing.T) {
	dir := t.TempDir()
	var cur int64 = 1000
	defer fakeV2RayUp(t, &cur)()

	c1 := NewCores(dir)
	c1.last["singbox"] = []byte(singboxStatsCfg)
	_ = c1.Collect()
	cur = 1600
	samples, _ := c1.BeginCollect()
	c1.RegisterPendingFrame(samples)
	c1.Close()

	c2 := NewCores(dir)
	defer c2.Close()
	c2.ResolveRecoveredFrame(false)
	c2.last["singbox"] = []byte(singboxStatsCfg)
	got := c2.Collect()
	if p, ok := sampleFor(got, "u1.i2"); !ok || p.up != 600 || p.down != 300 {
		t.Fatalf("re-collected delta %+v ok=%v, want the full 600/300", p, ok)
	}
}

// A corrupt state file must not crash-loop the agent: it re-baselines
// (the pre-T-02 behaviour) and collection continues.
func TestCorruptStatsStateRebaselines(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, statsStateFile), []byte("{not json"), 0o640); err != nil {
		t.Fatal(err)
	}
	var cur int64 = 5000
	defer fakeV2RayUp(t, &cur)()
	c := NewCores(dir)
	defer c.Close()
	c.last["singbox"] = []byte(singboxStatsCfg)
	if got := c.Collect(); len(got) != 0 {
		t.Fatalf("corrupt state should re-baseline, billed %+v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, statsStateFile+".bad")); err != nil {
		t.Fatalf("corrupt file should be moved aside: %v", err)
	}
}

// T-03, audit drill D: core counters and mark flows measure the same
// interval read at slightly different instants; the flow cumulative
// is the core cumulative plus the read-lag traffic W. The old max()
// merge kept the positive swings of W and over-billed. Modelled on
// the audit's synthetic sequence (real per-tick core deltas
// 100/1000/100/1000/100 = 2300, flow deltas inflated by the lag on
// busy ticks): the old merge bills 3500, the core-priority merge
// bills exactly 2300.
func TestMergeCorePriorityRemovesLagInflation(t *testing.T) {
	coreTicks := []int64{100, 1000, 100, 1000, 100}
	flowTicks := []int64{500, 600, 500, 1400, 100}
	var oldTotal, newTotal int64
	coreCum := map[string]bytePair{}
	flowCum := map[string]bytePair{}
	for i := range coreTicks {
		c := coreCum["u"]
		c.up += coreTicks[i]
		coreCum["u"] = c
		f := flowCum["u"]
		f.up += flowTicks[i]
		flowCum["u"] = f
		core := []wsproto.Sample{{Email: "u", Up: coreTicks[i]}}
		flow := []wsproto.Sample{{Email: "u", Up: flowTicks[i]}}
		old := maxMergeSamples(core, flow)
		if p, ok := sampleFor(old, "u"); ok {
			oldTotal += p.up
		}
		merged := mergeCorePriority(core, nil, flow, coreCum, flowCum)
		p, ok := sampleFor(merged, "u")
		if !ok {
			t.Fatalf("tick %d lost the sample", i)
		}
		newTotal += p.up
	}
	if oldTotal != 3500 {
		t.Fatalf("old max merge = %d, want 3500 (the audit's inflation model)", oldTotal)
	}
	if newTotal != 2300 {
		t.Fatalf("core-priority merge = %d, want exactly the real 2300", newTotal)
	}
}

// T-03, live core: the flow side is the same bytes through the laggy
// window and is ignored — even when its delta is larger, and even on
// a tick where the core delta is 0 (the lag catch-up tick bills via
// the core next tick, not twice).
func TestMergeCorePriorityLiveCoreIgnoresFlow(t *testing.T) {
	coreCum := map[string]bytePair{"u": {up: 50000, down: 50000}}
	flowCum := map[string]bytePair{"u": {up: 50400, down: 49800}}
	core := []wsproto.Sample{{Email: "u", Up: 0, Down: 120}}
	flow := []wsproto.Sample{{Email: "u", Up: 900, Down: 50}}
	merged := mergeCorePriority(core, nil, flow, coreCum, flowCum)
	p, ok := sampleFor(merged, "u")
	if !ok || p.up != 0 || p.down != 120 {
		t.Fatalf("merged %+v ok=%v, want 0/120 (flow lag ignored)", p, ok)
	}
}

// T-03, frozen core (Vision splice): the flow cumulative has run away
// from the core cumulative (handshake-sized), so the flow delta is
// the truth and bills in full — the behaviour the socket tests have
// always pinned.
func TestMergeCorePriorityFrozenCoreUsesFlow(t *testing.T) {
	coreCum := map[string]bytePair{"u": {up: 1250, down: 3400}}
	flowCum := map[string]bytePair{"u": {up: 7000, down: 15000}}
	core := []wsproto.Sample{{Email: "u", Up: 250, Down: 0}}
	flow := []wsproto.Sample{{Email: "u", Up: 1000, Down: 7000}}
	merged := mergeCorePriority(core, nil, flow, coreCum, flowCum)
	p, ok := sampleFor(merged, "u")
	if !ok || p.up != 1000 || p.down != 7000 {
		t.Fatalf("merged %+v ok=%v, want 1000/7000 (flow side)", p, ok)
	}
}

// T-03, flow-only user (no core stream at all): old max behaviour.
func TestMergeCorePriorityFlowOnlyUser(t *testing.T) {
	flow := []wsproto.Sample{{Email: "u", Up: 700, Down: 800}}
	merged := mergeCorePriority(nil, nil, flow, map[string]bytePair{}, map[string]bytePair{"u": {up: 700, down: 800}})
	p, ok := sampleFor(merged, "u")
	if !ok || p.up != 700 || p.down != 800 {
		t.Fatalf("merged %+v ok=%v, want the flow sample untouched", p, ok)
	}
}

// T-04: once the clash epoch is primed, a connection seen for the
// first time was born after the previous snapshot, so its full
// counters bill; on the priming snapshot they only baseline.
func TestClashFirstSightBillsAfterPrime(t *testing.T) {
	conns := []clashConn{{ID: "a", User: "u1", Up: 5000, Down: 9000}}
	samples, _ := clashDeltas(nil, conns, time.Now(), true)
	if len(samples) != 0 {
		t.Fatalf("priming snapshot billed %+v", samples)
	}
	samples, _ = clashDeltas(map[string]clashSnap{}, conns, time.Now(), false)
	if len(samples) != 1 || samples[0].Up != 5000 || samples[0].Down != 9000 {
		t.Fatalf("first sight after prime billed %+v, want the full 5000/9000", samples)
	}
}
