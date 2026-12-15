package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liking/internal/wsproto"
)

// tsFakeBins installs fake tailscale/tailscaled shell scripts on PATH.
// The tailscale script logs every invocation to $TS_LOG, answers
// `status --json` from $TS_FIXTURE, and (when $TS_REWRITE_DNS is set)
// rewrites $TS_RESOLV on `up` to simulate a resolver takeover.
func tsFakeBins(t *testing.T, fixture string) (logPath string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
echo "$@" >> "$TS_LOG"
if [ "$1" = "status" ]; then cat "$TS_FIXTURE"; exit 0; fi
if [ "$1" = "up" ] && [ -n "$TS_REWRITE_DNS" ]; then echo "nameserver 100.100.100.100" > "$TS_RESOLV"; fi
exit 0
`
	for _, name := range []string{"tailscale", "tailscaled"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fixturePath := filepath.Join(dir, "status.json")
	if err := os.WriteFile(fixturePath, []byte(fixture), 0o644); err != nil {
		t.Fatal(err)
	}
	logPath = filepath.Join(dir, "calls.log")
	t.Setenv("TS_LOG", logPath)
	t.Setenv("TS_FIXTURE", fixturePath)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logPath
}

func tsTestCores(t *testing.T) *Cores {
	t.Helper()
	c := &Cores{dir: t.TempDir()}
	// Isolate host files the reconcile touches.
	resolv := filepath.Join(t.TempDir(), "resolv.conf")
	if err := os.WriteFile(resolv, []byte("nameserver 1.1.1.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldResolv, oldEtc := tsResolvPath, tsEtcDefaultPath
	tsResolvPath = resolv
	tsEtcDefaultPath = filepath.Join(t.TempDir(), "tailscaled-default")
	t.Cleanup(func() { tsResolvPath, tsEtcDefaultPath = oldResolv, oldEtc })
	t.Setenv("TS_RESOLV", resolv)
	oldSvc := tsService
	var svcCalls [][]string
	tsService = func(args ...string) error {
		svcCalls = append(svcCalls, args)
		return nil
	}
	t.Cleanup(func() { tsService = oldSvc })
	return c
}

const tsStatusRunning = `{
  "Version": "1.82.0",
  "BackendState": "Running",
  "Self": {"ID": 555, "PublicKey": "nodekey:self", "HostName": "exit-a", "Online": true,
           "TailscaleIPs": ["100.64.0.1", "fd7a:115c:a1e0::1"]},
  "Peer": {
    "nodekey:aaa": {"ID": 1001, "PublicKey": "nodekey:aaa", "HostName": "phone", "Online": true, "RxBytes": 111, "TxBytes": 222},
    "nodekey:bbb": {"ID": 1002, "PublicKey": "nodekey:bbb", "HostName": "laptop", "Online": false, "RxBytes": 333, "TxBytes": 444}
  }
}`

func tsApply(t *testing.T, c *Cores, exits ...wsproto.TailscaleExit) {
	t.Helper()
	raw, err := json.Marshal(wsproto.TailscaleConfig{Exits: exits})
	if err != nil {
		t.Fatal(err)
	}
	c.applyTailscale(raw)
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	raw, _ := os.ReadFile(path)
	return string(raw)
}

func TestAgentTSJoinAndIdempotent(t *testing.T) {
	logPath := tsFakeBins(t, tsStatusRunning)
	c := tsTestCores(t)
	ex := wsproto.TailscaleExit{InboundID: 7, Hostname: "exit-a",
		LoginServer: "https://hs.example.com", AuthKey: "tskey-auth-x", Port: 41641}
	tsApply(t, c, ex)
	c.keepTailscale()
	log := readLog(t, logPath)
	if !strings.Contains(log, "up --login-server=https://hs.example.com --auth-key=tskey-auth-x --advertise-exit-node --accept-dns=false --accept-routes=false --hostname=exit-a") {
		t.Fatalf("up invocation missing/wrong:\n%s", log)
	}
	if _, ok := c.loadTSApplied(); !ok {
		t.Fatal("applied state not persisted")
	}
	// Daemon port pinned.
	raw, err := os.ReadFile(tsEtcDefaultPath)
	if err != nil || !strings.Contains(string(raw), `PORT="41641"`) {
		t.Fatalf("daemon port file: %v %q", err, raw)
	}
	// Second reconcile with the same spec and a Running daemon: no
	// new up (would zero the billing counters).
	before := strings.Count(log, "up ")
	c.tsMu.Lock()
	c.tsLastTry = time.Now().Add(-time.Minute)
	c.tsMu.Unlock()
	c.keepTailscale()
	after := strings.Count(readLog(t, logPath), "up ")
	if after != before {
		t.Fatalf("reconcile re-ran up: before=%d after=%d", before, after)
	}
}

func TestAgentTSLogoutOnEmpty(t *testing.T) {
	logPath := tsFakeBins(t, tsStatusRunning)
	c := tsTestCores(t)
	ex := wsproto.TailscaleExit{InboundID: 7, Hostname: "exit-a",
		LoginServer: "https://hs.example.com", AuthKey: "k", Port: 41641}
	tsApply(t, c, ex)
	c.keepTailscale()
	if _, ok := c.loadTSApplied(); !ok {
		t.Fatal("precondition: not joined")
	}
	tsApply(t, c) // empty exits
	c.keepTailscale()
	if !strings.Contains(readLog(t, logPath), "logout") {
		t.Fatalf("logout not called:\n%s", readLog(t, logPath))
	}
	if _, ok := c.loadTSApplied(); ok {
		t.Fatal("applied state must be cleared after logout")
	}
}

func TestAgentTSStatusParsing(t *testing.T) {
	tsFakeBins(t, tsStatusRunning)
	c := tsTestCores(t)
	tsApply(t, c, wsproto.TailscaleExit{InboundID: 7, Hostname: "exit-a",
		LoginServer: "https://hs.example.com", AuthKey: "k", Port: 41641})
	peers, exit, ok := c.TakeTSStatus()
	if !ok || exit == nil {
		t.Fatal("no TS status")
	}
	if exit.NodeID != "555" || !exit.LoggedIn || !exit.Online || exit.Version != "1.82.0" ||
		len(exit.IPs) != 2 || exit.IPs[0] != "100.64.0.1" || !exit.DNSIntact {
		t.Fatalf("exit stat %+v", exit)
	}
	if len(peers) != 2 {
		t.Fatalf("peers %v", peers)
	}
	byKey := map[string]wsproto.TSPeerStat{}
	for _, p := range peers {
		byKey[p.PublicKey] = p
	}
	if p := byKey["nodekey:aaa"]; p.NodeID != "1001" || p.Rx != 111 || p.Tx != 222 {
		t.Fatalf("peer aaa %+v", p)
	}
	if p := byKey["nodekey:bbb"]; p.NodeID != "1002" || p.Rx != 333 || p.Tx != 444 {
		t.Fatalf("peer bbb %+v", p)
	}
	// No desired state → silent.
	c2 := tsTestCores(t)
	if _, _, ok := c2.TakeTSStatus(); ok {
		t.Fatal("machine without TS desired state must stay silent")
	}
}

func TestAgentTSDNSDriftDetected(t *testing.T) {
	tsFakeBins(t, tsStatusRunning)
	t.Setenv("TS_REWRITE_DNS", "1")
	c := tsTestCores(t)
	tsApply(t, c, wsproto.TailscaleExit{InboundID: 7, Hostname: "exit-a",
		LoginServer: "https://hs.example.com", AuthKey: "k", Port: 41641})
	c.keepTailscale()
	_, exit, ok := c.TakeTSStatus()
	if !ok || exit == nil {
		t.Fatal("no TS status")
	}
	if exit.DNSIntact {
		t.Fatal("resolv.conf rewrite during up must surface as DNS drift")
	}
}
