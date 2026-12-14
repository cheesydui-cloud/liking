package agent

import (
	"fmt"
	"testing"
)

// T-04, audit drill C1: a connection born and closed entirely inside
// one 5s collect tick transferred 5000/9000 and was billed 0 by the
// clash path. The 1s sub-tick tracker sees it in a snapshot; being
// born after the previous snapshot, its full counters bill: 14000
// bytes total, nothing lost.
func TestClashTrackerShortLivedConnection(t *testing.T) {
	tr := newClashTracker()
	snaps := [][]clashConn{
		{}, // priming snapshot: no connections
		{{ID: "x", User: "u1", Up: 5000, Down: 9000}},
		{}, // already closed
	}
	n := 0
	tr.fetch = func(api string, emails map[uint32]string) ([]clashConn, error) {
		s := snaps[n]
		n++
		return s, nil
	}
	for range snaps {
		tr.pollOnce("127.0.0.1:60190", nil)
	}
	samples, _, _, ok := tr.snapshot()
	if !ok {
		t.Fatal("tracker never became active")
	}
	p, found := sampleFor(samples, "u1")
	if !found || p.up != 5000 || p.down != 9000 {
		t.Fatalf("billed %+v found=%v, want the full 5000/9000 (14000 bytes)", p, found)
	}
	// Committing the snapshot drains exactly those amounts: a second
	// snapshot must not bill them again.
	tr.subtract(samples)
	samples, _, _, _ = tr.snapshot()
	if len(samples) != 0 {
		t.Fatalf("double-billed after commit: %+v", samples)
	}
}

// T-04, audit drill C2: a long connection's closing tail. The tracker
// bills every growth step it snapshots; only the traffic after the
// last snapshot before the close is lost. With 1s polls that tail is
// at most ~1s of the connection's traffic (was: up to a full 5s
// collect tick, and the whole connection was invisible if it also
// was born inside the tick).
func TestClashTrackerClosingTailBoundedByPoll(t *testing.T) {
	tr := newClashTracker()
	// Polls at 1s spacing; the connection closes at 1000/1000 just
	// after the 900/900 snapshot.
	steps := [][]clashConn{
		{{ID: "a", User: "u1", Up: 100, Down: 100}}, // priming: baseline
		{{ID: "a", User: "u1", Up: 600, Down: 600}}, // +500/500
		{{ID: "a", User: "u1", Up: 900, Down: 900}}, // +300/300
		{}, // closed at 1000/1000
	}
	n := 0
	tr.fetch = func(api string, emails map[uint32]string) ([]clashConn, error) {
		s := steps[n]
		n++
		return s, nil
	}
	for range steps {
		tr.pollOnce("127.0.0.1:60190", nil)
	}
	samples, _, _, ok := tr.snapshot()
	if !ok {
		t.Fatal("tracker never became active")
	}
	p, found := sampleFor(samples, "u1")
	if !found {
		t.Fatal("no sample")
	}
	// Billed: growth across snapshots = 800/800. Lost: the final
	// 100/100 that flowed in the last sub-tick before the close —
	// the documented residual, bounded by the 1s poll, not the old
	// 5s tick (under the old path this connection's post-baseline
	// growth inside one collect tick was at the same mercy, and a
	// shorter-lived sibling would have billed 0 entirely).
	if p.up != 800 || p.down != 800 {
		t.Fatalf("billed %+v, want 800/800 (tail loss 100/100)", p)
	}
}

// A failed poll keeps the tracker state: no phantom deltas, and the
// next successful poll diffs against the last good snapshot.
func TestClashTrackerFetchFailureKeepsState(t *testing.T) {
	tr := newClashTracker()
	calls := 0
	tr.fetch = func(api string, emails map[uint32]string) ([]clashConn, error) {
		calls++
		if calls == 2 {
			return nil, fmt.Errorf("api down")
		}
		return []clashConn{{ID: "a", User: "u1", Up: int64(100 * calls), Down: 0}}, nil
	}
	tr.pollOnce("x", nil) // baseline 100
	tr.pollOnce("x", nil) // fails
	tr.pollOnce("x", nil) // 300 -> +200 since the last good snapshot
	samples, _, _, ok := tr.snapshot()
	if !ok {
		t.Fatal("tracker should be active")
	}
	p, found := sampleFor(samples, "u1")
	if !found || p.up != 200 {
		t.Fatalf("billed %+v found=%v, want +200 across the failed poll", p, found)
	}
}
