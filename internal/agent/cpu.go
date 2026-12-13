package agent

import (
	"bufio"
	"bytes"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// cpuSampler derives total CPU busy percent from two /proc/stat reads.
// The first sample after start only establishes the baseline.
type cpuSampler struct {
	mu        sync.Mutex
	lastIdle  uint64
	lastTotal uint64
	have      bool
}

func (s *cpuSampler) sample() (float64, bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, false
	}
	idle, total, ok := parseProcStatCPU(b)
	if !ok {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.have {
		s.lastIdle, s.lastTotal, s.have = idle, total, true
		return 0, false
	}
	pct, ok := cpuPercentBetween(s.lastIdle, s.lastTotal, idle, total)
	if ok {
		s.lastIdle, s.lastTotal = idle, total
	}
	return pct, ok
}

// parseProcStatCPU reads the aggregate "cpu" line of /proc/stat.
// idle counts the idle and iowait fields; total sums every field.
func parseProcStatCPU(b []byte) (idle, total uint64, ok bool) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		// fields[0]="cpu", then user nice system idle iowait irq softirq
		// steal guest guest_nice. At least idle (index 4) must exist.
		if len(fields) < 5 {
			return 0, 0, false
		}
		for i, f := range fields[1:] {
			n, err := strconv.ParseUint(f, 10, 64)
			if err != nil {
				return 0, 0, false
			}
			total += n
			if i == 3 || i == 4 { // idle, iowait
				idle += n
			}
		}
		return idle, total, true
	}
	return 0, 0, false
}

func cpuPercentBetween(prevIdle, prevTotal, idle, total uint64) (float64, bool) {
	if total <= prevTotal || idle < prevIdle {
		return 0, false
	}
	dTotal := total - prevTotal
	dIdle := idle - prevIdle
	if dIdle > dTotal {
		return 0, false
	}
	return float64(dTotal-dIdle) / float64(dTotal) * 100, true
}

func snapshotCPUCores() int { return runtime.NumCPU() }

func snapshotUptimeSec() (int64, bool) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, false
	}
	return parseUptime(b)
}

// parseUptime reads the first field of /proc/uptime (seconds, fractional).
func parseUptime(b []byte) (int64, bool) {
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, false
	}
	f, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || f < 0 {
		return 0, false
	}
	return int64(f), true
}
