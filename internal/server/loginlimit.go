package server

import (
	"sync"
	"time"
)

type loginLimiter struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{fails: map[string][]time.Time{}}
}

func (l *loginLimiter) Allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	cut := now.Add(-10 * time.Minute)
	arr := l.fails[ip]
	kept := arr[:0]
	for _, t := range arr {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= 8 {
		l.fails[ip] = kept
		return false
	}
	l.fails[ip] = append(kept, now)
	// v0.11.0 #20: the key map only ever grew — one entry per source
	// IP, forever. Opportunistically sweep expired keys once the map
	// is large; entries inside the window are untouched, so limiting
	// behaviour is identical.
	if len(l.fails) > 512 {
		for k, arr := range l.fails {
			alive := false
			for _, t := range arr {
				if t.After(cut) {
					alive = true
					break
				}
			}
			if !alive {
				delete(l.fails, k)
			}
		}
	}
	return true
}

func (l *loginLimiter) Clear(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, ip)
}
