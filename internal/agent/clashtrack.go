package agent

import (
	"sync"
	"time"

	"liking/internal/wsproto"
)

// T-04: the clash /connections path only sees connections that are
// alive at the moment of a snapshot. With snapshots only at the 5s
// collect tick, a connection born and closed inside one tick was
// billed 0, and a closing connection lost up to 5s of tail. The
// tracker polls the same API every second while the clash path is the
// active sing-box source, accumulating per-user deltas into a buffer
// that the collect drains. The blindness window shrinks from 5s to
// 1s: a connection that appears in at least one sub-tick snapshot is
// billed from its first sight (it was born after the previous
// snapshot, so its cumulative counters are entirely new traffic).
// What remains invisible, honestly: connections that live and die
// entirely between two 1s polls, and the tail after a connection's
// last snapshot (at most ~1s of that connection's traffic).
type clashTracker struct {
	mu     sync.Mutex
	fetch  func(api string, emails map[uint32]string) ([]clashConn, error)
	last   map[string]clashSnap
	primed bool
	buf    map[string]bytePair
	active bool // at least one successful poll in the current epoch
}

func newClashTracker() *clashTracker {
	return &clashTracker{
		fetch: fetchClashConns,
		last:  map[string]clashSnap{},
		buf:   map[string]bytePair{},
	}
}

// pollOnce takes one snapshot and folds its deltas into the buffer.
func (t *clashTracker) pollOnce(api string, emails map[uint32]string) {
	conns, err := t.fetch(api, emails)
	if err != nil {
		noteStatsFail("sing-box", err)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	deltas, next := clashDeltas(t.last, conns, time.Now(), !t.primed)
	t.primed = true
	t.last = next
	t.active = true
	for _, s := range deltas {
		a := t.buf[s.Email]
		a.up += s.Up
		a.down += s.Down
		t.buf[s.Email] = a
	}
}

// snapshot copies the buffered deltas and the connection cursor for a
// collect. The buffer itself is only reduced when the collect commits
// (subtract), so an un-acked frame never loses these bytes.
func (t *clashTracker) snapshot() (samples []wsproto.Sample, last map[string]clashSnap, tracked map[string]struct{}, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.active {
		return nil, nil, nil, false
	}
	last = copyClash(t.last)
	tracked = map[string]struct{}{}
	for email, a := range t.buf {
		if a.up == 0 && a.down == 0 {
			continue
		}
		samples = append(samples, wsproto.Sample{Email: email, Up: a.up, Down: a.down})
		tracked[email] = struct{}{}
	}
	return samples, last, tracked, true
}

// subtract removes committed amounts from the buffer (the collect that
// snapshotted them was acked). Amounts polled in the meantime stay.
func (t *clashTracker) subtract(samples []wsproto.Sample) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, s := range samples {
		a, ok := t.buf[s.Email]
		if !ok {
			continue
		}
		a.up -= s.Up
		a.down -= s.Down
		if a.up < 0 {
			a.up = 0
		}
		if a.down < 0 {
			a.down = 0
		}
		if a.up == 0 && a.down == 0 {
			delete(t.buf, s.Email)
			continue
		}
		t.buf[s.Email] = a
	}
}

// reset starts a new epoch: the v2ray_api path took over (its commit
// clears the clash cursor), or the clash API went away. Buffered clash
// deltas are dropped because the core counters now cover the same
// interval — billing both would double-count.
func (t *clashTracker) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.last = map[string]clashSnap{}
	t.buf = map[string]bytePair{}
	t.primed = false
	t.active = false
}

// ensureClashTracker starts the 1s polling goroutine the first time
// the clash path can be needed. It idles unless a sing-box clash API
// is configured without v2ray_api stats (the same condition under
// which peekClash falls back to clash).
func (c *Cores) ensureClashTracker() {
	c.trackerOnce.Do(func() {
		go c.clashTrackLoop()
	})
}

func (c *Cores) clashTrackLoop() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-c.stopWatch:
			return
		case <-tick.C:
			c.clashTrackOnce()
		}
	}
}

func (c *Cores) clashTrackOnce() {
	c.mu.Lock()
	api := c.singboxAPI
	raw := append([]byte(nil), c.last["singbox"]...)
	emails := acctEmailMap(c.acctMarks)
	c.mu.Unlock()
	if api == "" {
		c.tracker.reset()
		return
	}
	if _, ok := singboxStatsListen(raw); ok {
		// v2ray_api counters are the sing-box source; clash must not
		// accumulate a parallel copy of the same bytes.
		c.tracker.reset()
		return
	}
	c.tracker.pollOnce(api, emails)
}
