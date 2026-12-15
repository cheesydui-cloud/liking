package agent

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"liking/internal/wsproto"
)

// wgDialState remembers a listen port and peer endpoints that the pushed
// conf does not contain. A wg-quick bounce (interface-level change,
// agent restart with a stale disk conf) recreates the device and drops
// the endpoints the server learned from live traffic; the next apply
// puts them back so server→client traffic does not wait for the client's
// next keepalive. (Plain syncconf was verified in the v0.13.0 rework to
// KEEP learned endpoints — this state exists for the bounce path, and
// for the dual-machine policy routing that used to share this file it
// is gone entirely.)
type wgDialState struct {
	ListenPort int               `json:"listen_port,omitempty"`
	Peers      map[string]string `json:"peers,omitempty"`
}

func (c *Cores) keepWireGuard() {
	c.mu.Lock()
	dir := c.dir
	var cfg wsproto.WireGuardConfig
	_ = json.Unmarshal(c.lastReq["wireguard"], &cfg)
	tunnels := activeWGTunnels(cfg)
	c.mu.Unlock()
	for _, t := range tunnels {
		keepWGPath(dir, t.Iface, t.Conf)
	}
}

func keepWGPath(dir, iface, conf string) {
	iface = strings.TrimSpace(iface)
	conf = strings.TrimSpace(conf)
	if iface == "" || conf == "" {
		return
	}
	kernel := readWGDumpDial(iface)
	st := mergeWGDial(loadWGDial(dir, iface), kernel)
	saveWGDial(dir, iface, st)
	restoreWGDial(iface, conf, st, kernel)
}

func noteWGDial(dir, iface string) {
	iface = strings.TrimSpace(iface)
	if iface == "" {
		return
	}
	kernel := readWGDumpDial(iface)
	if kernel.ListenPort == 0 && len(kernel.Peers) == 0 {
		return
	}
	saveWGDial(dir, iface, mergeWGDial(loadWGDial(dir, iface), kernel))
}

func wgDialPath(dir, iface string) string {
	iface = strings.TrimSpace(iface)
	if iface == "" {
		iface = "likingwg0"
	}
	return filepath.Join(dir, "wg-dial-"+iface+".json")
}

func loadWGDial(dir, iface string) wgDialState {
	if strings.TrimSpace(dir) == "" {
		return wgDialState{}
	}
	st := readWGDialFile(wgDialPath(dir, iface))
	if st.ListenPort == 0 && len(st.Peers) == 0 && (strings.TrimSpace(iface) == "" || strings.TrimSpace(iface) == "likingwg0") {
		st = readWGDialFile(filepath.Join(dir, "wg-dial.json"))
	}
	return st
}

func readWGDialFile(path string) wgDialState {
	body, err := os.ReadFile(path)
	if err != nil {
		return wgDialState{}
	}
	var st wgDialState
	if json.Unmarshal(body, &st) != nil {
		return wgDialState{}
	}
	return st
}

func saveWGDial(dir, iface string, st wgDialState) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	if st.ListenPort == 0 && len(st.Peers) == 0 {
		return
	}
	body, err := json.Marshal(st)
	if err != nil {
		return
	}
	_ = os.WriteFile(wgDialPath(dir, iface), body, 0o600)
}

func mergeWGDial(st wgDialState, kernel wgDumpDial) wgDialState {
	if kernel.ListenPort > 0 {
		st.ListenPort = kernel.ListenPort
	}
	if st.Peers == nil && len(kernel.Peers) > 0 {
		st.Peers = map[string]string{}
	}
	for pub, ep := range kernel.Peers {
		if ep == "" || ep == "(none)" {
			continue
		}
		if st.Peers == nil {
			st.Peers = map[string]string{}
		}
		st.Peers[canonicalWGKey(pub)] = ep
	}
	return st
}

type wgDumpDial struct {
	ListenPort int
	Peers      map[string]string
}

func readWGDumpDial(iface string) wgDumpDial {
	bin := lookBin("wg")
	if bin == "" || strings.TrimSpace(iface) == "" {
		return wgDumpDial{}
	}
	raw, ok := wgShow(bin, iface, "dump")
	if !ok {
		return wgDumpDial{}
	}
	return parseWGDumpDial(raw)
}

func parseWGDumpDial(dump string) wgDumpDial {
	out := wgDumpDial{Peers: map[string]string{}}
	lines := strings.Split(strings.ReplaceAll(dump, "\r\n", "\n"), "\n")
	seenIface := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		cols := strings.Split(line, "\t")
		if !seenIface && len(cols) >= 3 && looksLikeWGKey(cols[0]) && !looksLikeWGKey(strings.TrimSpace(cols[2])) {
			if n, err := strconv.Atoi(strings.TrimSpace(cols[2])); err == nil && n > 0 && n <= 65535 {
				out.ListenPort = n
			}
			seenIface = true
			continue
		}
		seenIface = true
		shift := 0
		if len(cols) >= 2 && !looksLikeWGKey(cols[0]) && looksLikeWGKey(cols[1]) {
			shift = 1
		}
		if len(cols) < shift+3 {
			continue
		}
		pub := strings.TrimSpace(cols[shift])
		ep := strings.TrimSpace(cols[shift+2])
		if pub == "" || pub == "(none)" || ep == "" || ep == "(none)" {
			continue
		}
		out.Peers[canonicalWGKey(pub)] = ep
	}
	return out
}

func restoreWGDial(iface, conf string, st wgDialState, kernel wgDumpDial) {
	if wgConfListenPort(conf) == 0 && st.ListenPort > 0 && kernel.ListenPort != st.ListenPort {
		wgSet(iface, "listen-port", strconv.Itoa(st.ListenPort))
	}
	for pub := range wgPeersWithoutEndpoint(conf) {
		key := canonicalWGKey(pub)
		ep := ""
		if st.Peers != nil {
			ep = st.Peers[key]
		}
		if ep == "" || ep == "(none)" {
			continue
		}
		if kernel.Peers != nil && kernel.Peers[key] != "" && kernel.Peers[key] != "(none)" {
			continue
		}
		if wgSet(iface, "peer", pub, "endpoint", ep) {
			log.Printf("agent: wireguard restored peer endpoint")
		}
	}
}

func wgPeersWithoutEndpoint(conf string) map[string]string {
	out := map[string]string{}
	var pub, allowed string
	hasEndpoint := false
	flush := func() {
		if pub != "" && !hasEndpoint {
			out[pub] = allowed
		}
		pub, allowed = "", ""
		hasEndpoint = false
	}
	inPeer := false
	for _, line := range strings.Split(strings.ReplaceAll(conf, "\r\n", "\n"), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "[") {
			if inPeer {
				flush()
			}
			inPeer = strings.EqualFold(trim, "[Peer]")
			continue
		}
		if !inPeer || trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		parts := strings.SplitN(trim, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(parts[0]))
		v := strings.TrimSpace(parts[1])
		switch k {
		case "publickey":
			pub = v
		case "allowedips":
			allowed = v
		case "endpoint":
			hasEndpoint = v != ""
		}
	}
	if inPeer {
		flush()
	}
	return out
}

func wgSet(iface string, args ...string) bool {
	bin := lookBin("wg")
	if bin == "" || strings.TrimSpace(iface) == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	full := append([]string{"set", iface}, args...)
	if err := exec.CommandContext(ctx, bin, full...).Run(); err != nil {
		log.Printf("agent: wg set: %v", err)
		return false
	}
	return true
}
