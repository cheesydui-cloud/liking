package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"liking/internal/wsproto"
)

// Tailscale exit-node management (v0.15.0). The panel's ApplyConfig
// carries the desired state; this file reconciles tailscaled to it
// from the watchdog loop, never inside Apply itself — installing a
// package or joining a tailnet can take minutes and must not hold an
// apply ack hostage. Reconcile is idempotent and drift-driven: when
// the applied spec matches and the daemon reports Running, it does
// nothing.
//
// Isolation contract (plan §2.3), enforced here:
//   - --accept-dns=false always: tailscaled never touches the host
//     resolver. /etc/resolv.conf is hashed before the first join and
//     re-checked after; a change is reported to the panel as drift.
//   - No --exit-node is ever passed: this machine IS the exit, so the
//     default route is never rewritten.
//   - The daemon listen port is pinned to the node's port through
//     /etc/default/tailscaled (PORT=), which the port-conflict check
//     on the panel side already accounts for.

type tsNodeJSON struct {
	ID           json.Number `json:"ID"`
	PublicKey    string      `json:"PublicKey"`
	HostName     string      `json:"HostName"`
	Online       bool        `json:"Online"`
	RxBytes      int64       `json:"RxBytes"`
	TxBytes      int64       `json:"TxBytes"`
	TailscaleIPs []string    `json:"TailscaleIPs"`
}

type tsStatusJSON struct {
	Version      string                 `json:"Version"`
	BackendState string                 `json:"BackendState"`
	Self         *tsNodeJSON            `json:"Self"`
	Peer         map[string]*tsNodeJSON `json:"Peer"`
}

// tsStateFile persists what this agent last joined as, so a restart
// can tell "already joined as exactly this" from drift without
// bouncing the daemon (a bounce would zero the billing counters).
type tsAppliedState struct {
	SpecHash    string `json:"spec_hash"`
	LoginServer string `json:"login_server"`
	Hostname    string `json:"hostname"`
	Port        int    `json:"port"`
}

func tsSpecHash(ex wsproto.TailscaleExit) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		ex.LoginServer, ex.AuthKey, ex.Hostname, strconv.Itoa(ex.Port),
	}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func (c *Cores) tsStatePath() string { return filepath.Join(c.dir, "tailscale-applied.json") }

func (c *Cores) loadTSApplied() (tsAppliedState, bool) {
	raw, err := os.ReadFile(c.tsStatePath())
	if err != nil {
		return tsAppliedState{}, false
	}
	var st tsAppliedState
	if json.Unmarshal(raw, &st) != nil || st.SpecHash == "" {
		return tsAppliedState{}, false
	}
	return st, true
}

func (c *Cores) saveTSApplied(st tsAppliedState) {
	raw, err := json.Marshal(st)
	if err != nil {
		return
	}
	_ = os.WriteFile(c.tsStatePath(), raw, 0o600)
}

func (c *Cores) clearTSApplied() {
	_ = os.Remove(c.tsStatePath())
}

// applyTailscale records the desired state. Old panels send no field
// at all: the running exit is then left exactly as it is.
func (c *Cores) applyTailscale(raw json.RawMessage) {
	if !hasCfg(raw) {
		return
	}
	var cfg wsproto.TailscaleConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		log.Printf("agent tailscale: 配置无效: %v", err)
		return
	}
	c.tsMu.Lock()
	c.tsWant = &cfg
	c.tsMu.Unlock()
}

func (c *Cores) tsDesired() *wsproto.TailscaleConfig {
	c.tsMu.Lock()
	defer c.tsMu.Unlock()
	return c.tsWant
}

var tsResolvPath = "/etc/resolv.conf"
var tsEtcDefaultPath = "/etc/default/tailscaled"

func resolvHash() string {
	raw, err := os.ReadFile(tsResolvPath)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// keepTailscale is the watchdog-driven reconcile. Cheap on the happy
// path: one status read per throttle window.
func (c *Cores) keepTailscale() {
	want := c.tsDesired()
	if want == nil {
		return
	}
	c.tsMu.Lock()
	if time.Since(c.tsLastTry) < 20*time.Second && c.tsSpecKey == tsWantKey(want) {
		c.tsMu.Unlock()
		return
	}
	c.tsLastTry = time.Now()
	c.tsSpecKey = tsWantKey(want)
	c.tsMu.Unlock()

	if len(want.Exits) == 0 {
		if _, joined := c.loadTSApplied(); joined {
			c.tsLogout()
			c.clearTSApplied()
		}
		return
	}
	ex := want.Exits[0]
	hash := tsSpecHash(ex)
	applied, joined := c.loadTSApplied()
	st, _ := c.tsStatus()
	running := st != nil && st.BackendState == "Running" && st.Self != nil
	if joined && applied.SpecHash == hash && running {
		return
	}
	if err := c.tsJoin(ex); err != nil {
		log.Printf("agent tailscale: %v", err)
		return
	}
	c.saveTSApplied(tsAppliedState{
		SpecHash: hash, LoginServer: ex.LoginServer, Hostname: ex.Hostname, Port: ex.Port,
	})
}

func tsWantKey(cfg *wsproto.TailscaleConfig) string {
	if cfg == nil || len(cfg.Exits) == 0 {
		return "none"
	}
	return tsSpecHash(cfg.Exits[0])
}

// tsJoin performs the full bring-up: package, daemon port, service,
// login. Each step is skipped when already satisfied.
func (c *Cores) tsJoin(ex wsproto.TailscaleExit) error {
	if !haveTS() {
		if err := installTS(); err != nil {
			return err
		}
	}
	if err := c.tsEnsureDaemonPort(ex.Port); err != nil {
		return err
	}
	if err := tsService("enable", "--now", "tailscaled"); err != nil {
		return err
	}
	st, _ := c.tsStatus()
	if st != nil && st.BackendState == "Running" && st.Self != nil {
		applied, ok := c.loadTSApplied()
		if ok && applied.SpecHash == tsSpecHash(ex) {
			return nil
		}
	}
	before := resolvHash()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	args := []string{
		"up",
		"--login-server=" + ex.LoginServer,
		"--auth-key=" + ex.AuthKey,
		"--advertise-exit-node",
		"--accept-dns=false",
		"--accept-routes=false",
		"--hostname=" + ex.Hostname,
		"--timeout=45s",
	}
	out, err := tsRunCmd(ctx, lookBin("tailscale"), args...)
	if err != nil {
		return fmt.Errorf("tailscale up: %s", clipCmd([]byte(out), err))
	}
	c.tsMu.Lock()
	c.tsDNSBase = before
	c.tsDNSIntact = before == "" || resolvHash() == before
	c.tsMu.Unlock()
	return nil
}

func (c *Cores) tsLogout() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if bin := lookBin("tailscale"); bin != "" {
		_, _ = tsRunCmd(ctx, bin, "logout")
	}
}

// tsEnsureDaemonPort pins tailscaled's listen port via
// /etc/default/tailscaled (PORT=), restarting the daemon only when
// the value actually changes. A restart zeroes the peer counters;
// the panel's cursor logic treats that as a counter reset, exactly
// like a WG daemon bounce.
func (c *Cores) tsEnsureDaemonPort(port int) error {
	if port < 1 || port > 65535 {
		port = 41641
	}
	want := "PORT=\"" + strconv.Itoa(port) + "\""
	raw, _ := os.ReadFile(tsEtcDefaultPath)
	lines := strings.Split(string(raw), "\n")
	found := false
	changed := false
	for i, ln := range lines {
		if strings.HasPrefix(strings.TrimSpace(ln), "PORT=") {
			found = true
			if strings.TrimSpace(ln) != want {
				lines[i] = want
				changed = true
			}
		}
	}
	if !found {
		lines = append(lines, want)
		changed = true
	}
	if !changed {
		return nil
	}
	content := strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
	if err := os.WriteFile(tsEtcDefaultPath, []byte(content), 0o644); err != nil {
		return fmt.Errorf("写 %s: %w", tsEtcDefaultPath, err)
	}
	// Restart picks up the new port; ignore failures on machines
	// where the service is not up yet (enable --now follows).
	_ = tsService("restart", "tailscaled")
	return nil
}

// tsStatus reads `tailscale status --json` once. A missing binary or
// a stopped daemon is (nil, error) — callers treat both as "not up".
func (c *Cores) tsStatus() (*tsStatusJSON, error) {
	bin := lookBin("tailscale")
	if bin == "" {
		return nil, fmt.Errorf("tailscale 未安装")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	out, err := tsRunCmd(ctx, bin, "status", "--json")
	if err != nil {
		return nil, fmt.Errorf("tailscale status: %s", clipCmd([]byte(out), err))
	}
	var st tsStatusJSON
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		return nil, fmt.Errorf("tailscale status 解析失败: %w", err)
	}
	return &st, nil
}

// TakeTSStatus is the stats-tick read: peer counters for billing and
// the self view for the panel's node state. It reports only when
// this machine is meant to run an exit (a desired state exists) and
// tailscaled answered; a machine without Tailscale stays silent so
// the panel never mistakes absence for zero traffic.
func (c *Cores) TakeTSStatus() ([]wsproto.TSPeerStat, *wsproto.TSExitStat, bool) {
	want := c.tsDesired()
	if want == nil || len(want.Exits) == 0 {
		return nil, nil, false
	}
	st, err := c.tsStatus()
	if err != nil || st == nil || st.Self == nil {
		return nil, nil, false
	}
	var peers []wsproto.TSPeerStat
	for _, p := range st.Peer {
		if p == nil {
			continue
		}
		peers = append(peers, wsproto.TSPeerStat{
			NodeID:    p.ID.String(),
			PublicKey: p.PublicKey,
			Rx:        p.RxBytes,
			Tx:        p.TxBytes,
		})
	}
	c.tsMu.Lock()
	intact := c.tsDNSBase == "" || c.tsDNSIntact
	c.tsMu.Unlock()
	exit := &wsproto.TSExitStat{
		NodeID:    st.Self.ID.String(),
		IPs:       append([]string(nil), st.Self.TailscaleIPs...),
		Online:    st.Self.Online,
		LoggedIn:  st.BackendState == "Running",
		DNSIntact: intact,
		Version:   st.Version,
	}
	return peers, exit, true
}
