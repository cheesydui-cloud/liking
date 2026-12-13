package agent

import (
	"math"
	"testing"
)

func TestParseProcStatCPU(t *testing.T) {
	b := []byte("cpu  100 0 100 800 200 0 0 0 0 0\ncpu0 50 0 50 400 100 0 0 0 0 0\nintr 123\n")
	idle, total, ok := parseProcStatCPU(b)
	if !ok {
		t.Fatal("parse failed")
	}
	// idle = idle(800) + iowait(200); total = 100+100+800+200 = 1200.
	if idle != 1000 || total != 1200 {
		t.Fatalf("idle=%d total=%d, want 1000/1200", idle, total)
	}
}

func TestParseProcStatCPUBad(t *testing.T) {
	for _, b := range [][]byte{
		{},
		[]byte("cpu0 1 2 3 4\n"), // per-core line only, no aggregate
		[]byte("cpu  a b c d\n"),
		[]byte("cpu  1 2\n"),
	} {
		if _, _, ok := parseProcStatCPU(b); ok {
			t.Errorf("parseProcStatCPU(%q) ok, want failure", b)
		}
	}
}

func TestCPUPercentBetween(t *testing.T) {
	// prev idle 1000/1200 -> next idle 1900/2200: busy 100 of 1000 = 10%.
	pct, ok := cpuPercentBetween(1000, 1200, 1900, 2200)
	if !ok || math.Abs(pct-10) > 0.001 {
		t.Fatalf("pct=%v ok=%v, want 10/true", pct, ok)
	}
	if pct, ok := cpuPercentBetween(0, 100, 100, 200); !ok || pct != 0 {
		t.Fatalf("all-idle pct=%v ok=%v, want 0/true", pct, ok)
	}
	if _, ok := cpuPercentBetween(0, 100, 0, 100); ok {
		t.Fatal("zero delta should not be ok (counter reset / no progress)")
	}
	if _, ok := cpuPercentBetween(500, 1000, 400, 2000); ok {
		t.Fatal("idle going backwards should not be ok")
	}
}

func TestCPUSamplerFirstSampleIsBaseline(t *testing.T) {
	// The sampler reads the real /proc/stat; only the baseline behaviour
	// is asserted so the test stays machine-independent.
	s := &cpuSampler{}
	if _, ok := s.sample(); ok {
		t.Fatal("first sample must report not-ok (baseline only)")
	}
}

func TestParseUptime(t *testing.T) {
	sec, ok := parseUptime([]byte("12345.67 8901.23\n"))
	if !ok || sec != 12345 {
		t.Fatalf("sec=%d ok=%v, want 12345/true", sec, ok)
	}
	for _, b := range [][]byte{{}, []byte("abc def"), []byte("-5 0")} {
		if _, ok := parseUptime(b); ok {
			t.Errorf("parseUptime(%q) ok, want failure", b)
		}
	}
}
