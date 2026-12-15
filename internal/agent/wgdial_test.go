package agent

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The dual-machine policy tests (wgIsolateDeletes / wgRouteWouldSteal /
// wgPolicyRules) were deleted with the policy machinery in v0.13.0. What
// remains here covers the dial-state piece: the listen port and learned
// peer endpoints that a wg-quick bounce would otherwise drop.

func TestWGPeersWithoutEndpoint(t *testing.T) {
	conf := "[Peer]\nPublicKey = aaa\nAllowedIPs = 10.7.0.10/32\n\n[Peer]\nPublicKey = bbb\nEndpoint = cm.example:10433\nAllowedIPs = 10.7.0.11/32\n"
	got := wgPeersWithoutEndpoint(conf)
	if got["aaa"] != "10.7.0.10/32" {
		t.Fatalf("aaa %+v", got)
	}
	if _, ok := got["bbb"]; ok {
		t.Fatal("peer with endpoint should stay")
	}
}

func TestLoadWGDialFallsBackToLegacyFile(t *testing.T) {
	dir := t.TempDir()
	body := []byte(`{"listen_port":51820,"peers":{"abc":"198.51.100.9:51820"}}`)
	if err := os.WriteFile(filepath.Join(dir, "wg-dial.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	st := loadWGDial(dir, "likingwg0")
	if st.ListenPort != 51820 || st.Peers["abc"] != "198.51.100.9:51820" {
		t.Fatalf("legacy %+v", st)
	}
	saveWGDial(dir, "likingwg1", wgDialState{ListenPort: 10434})
	other := loadWGDial(dir, "likingwg1")
	if other.ListenPort != 10434 || len(other.Peers) != 0 {
		t.Fatalf("split %+v", other)
	}
	if loadWGDial(dir, "likingwg1").ListenPort == loadWGDial(dir, "likingwg0").ListenPort && loadWGDial(dir, "likingwg1").Peers["abc"] != "" {
		t.Fatal("second tunnel read the first tunnel dial state")
	}
}

func TestParseWGDumpDial(t *testing.T) {
	iface := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	peer := base64.StdEncoding.EncodeToString([]byte("abcdef0123456789abcdef0123456789"))
	dump := iface + "\t" + iface + "\t51820\t51820\n" + peer + "\t(none)\t99.29.110.122:51820\t10.7.0.10/32\t1\t2\t3\t25\n"
	got := parseWGDumpDial(dump)
	if got.ListenPort != 51820 {
		t.Fatalf("port %d", got.ListenPort)
	}
	if got.Peers[canonicalWGKey(peer)] != "99.29.110.122:51820" {
		t.Fatalf("peers %+v", got.Peers)
	}
	if strings.Contains(dump, "private") {
		t.Fatal("fixture drift")
	}
}
