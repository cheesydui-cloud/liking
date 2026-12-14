package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Item 12: the committed-cursor side of stats-state persistence is
// throttled; pending-frame persistence is not. These tests pin both
// halves, plus the shutdown flush and the crash-recovery semantics
// inside the throttle window.

func setThrottleInterval(t *testing.T, d time.Duration) {
	t.Helper()
	old := statsCommittedFlushInterval
	statsCommittedFlushInterval = d
	t.Cleanup(func() { statsCommittedFlushInterval = old })
}

func readStateFile(t *testing.T, dir string) statsStateJSON {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, statsStateFile))
	if err != nil {
		t.Fatalf("read stats state: %v", err)
	}
	var st statsStateJSON
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatalf("decode stats state: %v", err)
	}
	return st
}

func stateWrites(c *Cores) int64 {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.statsStateWrites
}

// A registered pending frame must be on disk the moment
// RegisterPendingFrame returns, no matter how wide the committed
// throttle window is; and discarding it must erase it from disk
// immediately too (a resurrected discard would double-bill).
func TestPendingFramePersistedImmediatelyUnderThrottle(t *testing.T) {
	setThrottleInterval(t, time.Hour)
	dir := t.TempDir()
	var cur int64 = 1000
	defer fakeV2RayUp(t, &cur)()

	c := NewCores(dir)
	defer c.Close()
	c.last["singbox"] = []byte(singboxStatsCfg)
	if got := c.Collect(); len(got) != 0 {
		t.Fatalf("baseline billed %+v", got)
	}
	cur = 1600
	samples, session := c.BeginCollect()
	id := c.RegisterPendingFrame(samples)
	st := readStateFile(t, dir)
	if st.Pending == nil || st.Pending.FrameID != id {
		t.Fatalf("pending frame not on disk immediately: %+v", st.Pending)
	}
	session.Discard()
	st = readStateFile(t, dir)
	if st.Pending != nil {
		t.Fatalf("discarded frame still on disk: %+v", st.Pending)
	}
}

// Inside the throttle window, repeated commits write the state file
// zero extra times and the on-disk committed cursor stays stale;
// once the window has passed the next commit writes again.
func TestCommittedWritesCoalescedInWindow(t *testing.T) {
	setThrottleInterval(t, time.Hour)
	dir := t.TempDir()
	var cur int64 = 1000
	defer fakeV2RayUp(t, &cur)()

	c := NewCores(dir)
	defer c.Close()
	c.last["singbox"] = []byte(singboxStatsCfg)
	_ = c.Collect() // baseline: first write is never throttled
	w0 := stateWrites(c)
	if w0 != 1 {
		t.Fatalf("baseline writes = %d, want 1", w0)
	}
	for _, next := range []int64{1600, 2200, 2800} {
		cur = next
		_ = c.Collect()
	}
	if got := stateWrites(c); got != w0 {
		t.Fatalf("writes inside window = %d, want still %d (coalesced)", got, w0)
	}
	st := readStateFile(t, dir)
	if p := st.Committed.Singbox["u1.i2"]; p.Up != 1000 {
		t.Fatalf("on-disk committed cursor = %d, want stale 1000 inside window", p.Up)
	}
	// Window over: the next commit flushes the latest cursors.
	statsCommittedFlushInterval = 0
	cur = 3400
	_ = c.Collect()
	if got := stateWrites(c); got != w0+1 {
		t.Fatalf("writes after window = %d, want %d", got, w0+1)
	}
	st = readStateFile(t, dir)
	if p := st.Committed.Singbox["u1.i2"]; p.Up != 3400 {
		t.Fatalf("on-disk committed cursor = %d, want 3400 after window", p.Up)
	}
}

// A clean shutdown flushes whatever the throttle is holding back, so
// the next process resumes from the true committed cursor.
func TestShutdownFlushPersistsThrottledCommitted(t *testing.T) {
	setThrottleInterval(t, time.Hour)
	dir := t.TempDir()
	var cur int64 = 1000
	defer fakeV2RayUp(t, &cur)()

	c1 := NewCores(dir)
	c1.last["singbox"] = []byte(singboxStatsCfg)
	_ = c1.Collect()
	cur = 1600
	_ = c1.Collect() // committed in memory, throttled on disk
	if p := readStateFile(t, dir).Committed.Singbox["u1.i2"]; p.Up != 1000 {
		t.Fatalf("pre-shutdown on-disk cursor = %d, want stale 1000", p.Up)
	}
	c1.Close()
	if p := readStateFile(t, dir).Committed.Singbox["u1.i2"]; p.Up != 1600 {
		t.Fatalf("post-shutdown on-disk cursor = %d, want flushed 1600", p.Up)
	}

	cur = 2600 // core kept counting while the agent was down
	c2 := NewCores(dir)
	defer c2.Close()
	c2.last["singbox"] = []byte(singboxStatsCfg)
	got := c2.Collect()
	if p, ok := sampleFor(got, "u1.i2"); !ok || p.up != 1000 || p.down != 500 {
		t.Fatalf("post-restart delta = %+v ok=%v, want 1000/500", p, ok)
	}
}

// Crash inside the throttle window after a billable frame committed:
// recovery is no worse than before the throttle. The frame is still
// on disk as pending (its registration write was immediate), the next
// process re-delivers it, and resolving it applies its Next cursors —
// the interval is neither lost nor billed twice.
func TestCrashAfterThrottledCommitRecoversFrame(t *testing.T) {
	setThrottleInterval(t, time.Hour)
	dir := t.TempDir()
	var cur int64 = 1000
	defer fakeV2RayUp(t, &cur)()

	c1 := NewCores(dir)
	defer c1.Close() // runs after all assertions; c1 "crashed" until then
	c1.last["singbox"] = []byte(singboxStatsCfg)
	_ = c1.Collect()
	cur = 1600
	samples, session := c1.BeginCollect()
	id := c1.RegisterPendingFrame(samples)
	session.Commit() // acked and committed in memory; disk write throttled

	st := readStateFile(t, dir)
	if st.Pending == nil || st.Pending.FrameID != id {
		t.Fatalf("crashed agent left pending %+v, want frame %q still on disk", st.Pending, id)
	}

	c2 := NewCores(dir)
	defer c2.Close()
	gotID, recSamples, ok := c2.RecoveredFrame()
	if !ok || gotID != id {
		t.Fatalf("recovered id %q ok=%v, want %q", gotID, ok, id)
	}
	if p, ok := sampleFor(recSamples, "u1.i2"); !ok || p.up != 600 || p.down != 300 {
		t.Fatalf("recovered samples %+v ok=%v, want 600/300", p, ok)
	}
	c2.ResolveRecoveredFrame(true)
	c2.last["singbox"] = []byte(singboxStatsCfg)
	cur = 1900
	got := c2.Collect()
	if p, ok := sampleFor(got, "u1.i2"); !ok || p.up != 300 || p.down != 150 {
		t.Fatalf("post-recovery delta = %+v ok=%v, want 300/150 (no loss, no double-bill)", p, ok)
	}
}
