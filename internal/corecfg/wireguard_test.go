package corecfg

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"liking/internal/db"
)

func TestWireGuardKeyClamp(t *testing.T) {
	priv, pub, err := GenerateWireGuardKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(priv)
	if err != nil || len(raw) != 32 {
		t.Fatalf("priv %s", priv)
	}
	if raw[0]&7 != 0 || raw[31]&128 != 0 || raw[31]&64 == 0 {
		t.Fatalf("unclamped %x", raw)
	}
	again, err := wireGuardPublic(priv)
	if err != nil || again != pub {
		t.Fatalf("pub %s %s %v", again, pub, err)
	}
}

func TestNormalizeWireGuardKeepsKeys(t *testing.T) {
	in := &db.Inbound{Name: "us", Profile: ProfileWireGuard, Port: 51820, LineKind: "direct", Settings: "{}"}
	if err := Normalize(in, nil); err != nil {
		t.Fatal(err)
	}
	if in.Core != CoreWireGuard || in.Protocol != "wireguard" || in.Network != "udp" || in.RejectCN {
		t.Fatalf("spec %+v", in)
	}
	st := ParseSettings(in.Settings)
	priv, probe := st.String("private_key"), st.String("probe_private_key")
	if priv == "" || st.String("public_key") == "" || probe == "" || probe == priv {
		t.Fatal("keys")
	}
	// v0.13.0: no exit keypair is generated any more, and the blob is
	// stamped as a single-machine direct node.
	if st.String("exit_private_key") != "" || st.String("exit_public_key") != "" || st.String("exit_address") != "" {
		t.Fatal("exit keys still generated")
	}
	if st.String("wg_mode") != WGModeDirect {
		t.Fatal("wg_mode not stamped")
	}
	if st.String("probe_address") != WGProbeAddress || st.String("probe_public_key") == "" {
		t.Fatal("probe")
	}
	in.Settings = mustSettings(st)
	if err := Normalize(in, nil); err != nil {
		t.Fatal(err)
	}
	st2 := ParseSettings(in.Settings)
	if st2.String("private_key") != priv || st2.String("probe_private_key") != probe {
		t.Fatal("rotated")
	}
	if st2.String("network") != WGDefaultNetwork || st2.String("address") != WGDefaultAddress {
		t.Fatalf("addr %+v", st2)
	}
	chain := &db.Inbound{Name: "c", Profile: ProfileWireGuard, Port: 51820, LineKind: "chain", Settings: in.Settings}
	if err := Normalize(chain, nil); err == nil {
		t.Fatal("chain should fail")
	}
	wide := &db.Inbound{Name: "w", Profile: ProfileWireGuard, Port: 51820, LineKind: "direct", Settings: `{"network":"10.0.0.0/8","address":"10.0.0.1/8"}`}
	if err := Normalize(wide, nil); err == nil {
		t.Fatal("wide network")
	}
}

func TestNextWireGuardNetSkipsUsed(t *testing.T) {
	network, address, err := NextWireGuardNet(nil)
	if err != nil || network != "10.7.0.0/24" || address != "10.7.0.1/24" {
		t.Fatalf("empty %s %s %v", network, address, err)
	}
	network, address, err = NextWireGuardNet([]string{"10.7.0.0/24", "10.9.0.0/24"})
	if err != nil || network != "10.8.0.0/24" || address != "10.8.0.1/24" {
		t.Fatalf("gap %s %s %v", network, address, err)
	}
	network, _, err = NextWireGuardNet([]string{"10.7.0.0/16"})
	if err != nil || network != "10.8.0.0/24" {
		t.Fatalf("overlap %s %v", network, err)
	}
	fresh := &db.Inbound{Profile: ProfileWireGuard, Settings: `{"network":"10.7.0.0/24","address":"10.7.0.1/24"}`}
	used := []*db.Inbound{{ID: 4, Profile: ProfileWireGuard, Settings: `{"network":"10.7.0.0/24"}`}}
	if err := AssignFreshWireGuardNet(fresh, used); err != nil {
		t.Fatal(err)
	}
	st := ParseSettings(fresh.Settings)
	if st.String("network") != "10.8.0.0/24" || st.String("address") != "10.8.0.1/24" || st.String("exit_address") != "" {
		t.Fatalf("assign %+v", st)
	}
	custom := &db.Inbound{Profile: ProfileWireGuard, Settings: `{"network":"172.16.8.0/24","address":"172.16.8.1/24"}`}
	if err := AssignFreshWireGuardNet(custom, used); err != nil {
		t.Fatal(err)
	}
	if ParseSettings(custom.Settings).String("network") != "172.16.8.0/24" {
		t.Fatal("custom network rewritten")
	}
	edit := &db.Inbound{ID: 9, Profile: ProfileWireGuard, Settings: `{"network":"10.7.0.0/24"}`}
	if err := AssignFreshWireGuardNet(edit, used); err != nil {
		t.Fatal(err)
	}
	if ParseSettings(edit.Settings).String("network") != "10.7.0.0/24" {
		t.Fatal("edit rewritten")
	}
}

// TestWireGuardAllocUsesDot2 proves the retired exit reservation is gone:
// with .10–.254 taken, the allocator wraps to .2 (only the node's own .1
// stays reserved).
func TestWireGuardAllocUsesDot2(t *testing.T) {
	in := &db.Inbound{Name: "wg", Profile: ProfileWireGuard, Port: 51820, LineKind: "direct", Settings: "{}"}
	if err := Normalize(in, nil); err != nil {
		t.Fatal(err)
	}
	var existing []*db.Client
	for i := 10; i <= 254; i++ {
		existing = append(existing, &db.Client{UUID: fmt.Sprintf("10.7.0.%d/32", i)})
	}
	c, err := NewWireGuardClient(&db.User{ID: 1}, in, existing)
	if err != nil {
		t.Fatal(err)
	}
	if c.UUID != "10.7.0.2/32" {
		t.Fatalf("addr %s", c.UUID)
	}
}

func TestWireGuardAddressesAndConf(t *testing.T) {
	in := &db.Inbound{
		Name: "us", Profile: ProfileWireGuard, Port: 51820, LineKind: "direct",
		ServerHost: "cm.example", Settings: "{}",
	}
	if err := Normalize(in, nil); err != nil {
		t.Fatal(err)
	}
	c1, err := NewWireGuardClient(&db.User{ID: 1}, in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c1.UUID != "10.7.0.10/32" || c1.Password == "" || c1.Username == "" || c1.Email != "u1.i0" {
		t.Fatalf("c1 %+v", c1)
	}
	c2, err := NewWireGuardClient(&db.User{ID: 2}, in, []*db.Client{c1})
	if err != nil {
		t.Fatal(err)
	}
	if c2.UUID != "10.7.0.11/32" || c2.Username == c1.Username {
		t.Fatalf("c2 %+v", c2)
	}
	c1.Enabled = true
	c2.Enabled = true
	conf, peers, err := DirectConfig(in, []*db.Client{c2, c1})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(conf, "Table = off") {
		t.Fatalf("flags\n%s", conf)
	}
	// Single-machine shape: no policy routing, no fwmark, no default-route
	// peer, no machine-wide rp_filter zeroing.
	for _, bad := range []string{"FwMark", "ip rule", "lookup", "AllowedIPs = 0.0.0.0/0", "src_valid_mark", `echo 0 > "$f"`, "conf/*/rp_filter", "Endpoint ="} {
		if strings.Contains(conf, bad) {
			t.Fatalf("dual-machine residue %q\n%s", bad, conf)
		}
	}
	if !strings.Contains(conf, "sysctl -w net.ipv4.conf.%i.rp_filter=2") {
		t.Fatalf("iface rp_filter\n%s", conf)
	}
	if !strings.Contains(conf, "ip route replace 10.7.0.0/24 dev %i") || !strings.Contains(conf, "ip route del 10.7.0.0/24 dev %i") {
		t.Fatalf("route\n%s", conf)
	}
	if !strings.Contains(conf, "iptables -t nat -C POSTROUTING -s 10.7.0.0/24") || !strings.Contains(conf, "MASQUERADE") || !strings.Contains(conf, "iptables -t nat -D POSTROUTING -s 10.7.0.0/24") {
		t.Fatalf("nat\n%s", conf)
	}
	if !strings.Contains(conf, "iptables -I FORWARD 1 -i %i -j ACCEPT") || !strings.Contains(conf, "iptables -I FORWARD 1 -o %i -j ACCEPT") {
		t.Fatalf("forward\n%s", conf)
	}
	if !strings.Contains(conf, "AllowedIPs = 10.7.0.10/32") || !strings.Contains(conf, "AllowedIPs = 10.7.0.11/32") {
		t.Fatalf("peers\n%s", conf)
	}
	if !strings.Contains(conf, "# liking-email=u1.i0") || !strings.Contains(conf, "# liking-email=u2.i0") {
		t.Fatalf("peer email comment\n%s", conf)
	}
	if !strings.Contains(conf, "TCPMSS --set-mss 1240") || !strings.Contains(conf, "AllowedIPs = "+WGProbeAddress) {
		t.Fatalf("mss or probe\n%s", conf)
	}
	if !strings.Contains(conf, "modprobe xt_TCPMSS") || !strings.Contains(conf, `nft add rule ip liking_mss_%i forward iifname "%i"`) || strings.Contains(conf, "%!") {
		t.Fatalf("mss module\n%s", conf)
	}
	if !strings.Contains(conf, "udp --dport 51820") {
		t.Fatalf("udp allow\n%s", conf)
	}
	probePub := ParseSettings(in.Settings).String("probe_public_key")
	for _, p := range peers {
		if p.PublicKey == probePub || p.AllowedIPs == WGProbeAddress {
			t.Fatal("probe peer is billed")
		}
	}
	if len(peers) != 2 {
		t.Fatalf("peers %+v", peers)
	}
	if strings.Contains(conf, c1.Password) || strings.Contains(conf, c2.Password) {
		t.Fatal("client private key leaked into the server conf")
	}
	uri, err := ShareURI(in, c1)
	if err != nil || !strings.HasPrefix(uri, "wireguard://") {
		t.Fatalf("uri %s %v", uri, err)
	}
	if !strings.Contains(uri, "address=10.7.0.10") || !strings.Contains(uri, "mtu=1280") {
		t.Fatalf("uri %s", uri)
	}
	_, yaml, err := ClashProxyYAML(in, c1)
	if err != nil || !strings.Contains(yaml, "type: wireguard") || !strings.Contains(yaml, "ip: \"10.7.0.10\"") || !strings.Contains(yaml, "0.0.0.0/0") || strings.Contains(yaml, "::/0") || !strings.Contains(yaml, "remote-dns-resolve: true") {
		t.Fatalf("clash %v\n%s", err, yaml)
	}
	ob, err := SingboxOutbound(in, c1)
	if err != nil {
		t.Fatal(err)
	}
	ep := SingboxEndpoint(ob)
	if ep == nil || ep["type"] != "wireguard" || ep["tag"] != "us" {
		t.Fatalf("endpoint %+v", ep)
	}
	conf1, err := WireGuardClientConf(in, c1, "")
	if err != nil || !strings.Contains(conf1, "AllowedIPs = 0.0.0.0/0\n") || strings.Contains(conf1, "::/0") || strings.Contains(conf1, "Table = off") {
		t.Fatalf("client\n%s %v", conf1, err)
	}
	epPeers, _ := ep["peers"].([]any)
	if len(epPeers) != 1 {
		t.Fatalf("endpoint peers %+v", ep["peers"])
	}
	one, _ := epPeers[0].(map[string]any)
	ips, _ := one["allowed_ips"].([]string)
	if len(ips) != 1 || ips[0] != "0.0.0.0/0" {
		t.Fatalf("singbox allowed %v", one["allowed_ips"])
	}
}

func TestBuildWireGuardRev(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	srv, err := db.CreateServer(d, "cm", "203.0.113.8", "tok")
	if err != nil {
		t.Fatal(err)
	}
	in := &db.Inbound{
		ServerID: srv.ID, Name: "wg", Profile: ProfileWireGuard, Port: 51820,
		Enabled: true, LineKind: "direct", Settings: "{}", ServerHost: "203.0.113.8",
	}
	if err := Normalize(in, nil); err != nil {
		t.Fatal(err)
	}
	created, err := db.CreateInbound(d, in)
	if err != nil {
		t.Fatal(err)
	}
	b1, err := Build(d, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b1.Apply.WireGuard), "Table = off") || strings.Contains(string(b1.Apply.WireGuard), `"email"`) {
		t.Fatalf("empty peers %s", b1.Apply.WireGuard)
	}
	u, err := db.CreateUser(d, "alice", "hash", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewWireGuardClient(u, created, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.InboundID = created.ID
	c.Enabled = true
	if err := db.UpsertClient(d, c); err != nil {
		t.Fatal(err)
	}
	b2, err := Build(d, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if b1.Rev == b2.Rev || !strings.Contains(string(b2.Apply.WireGuard), c.Email) || !strings.Contains(string(b2.Apply.WireGuard), "10.7.0.10/32") {
		t.Fatalf("rev %s %s\n%s", b1.Rev, b2.Rev, b2.Apply.WireGuard)
	}
	if len(b2.Apply.Xray) > 0 {
		t.Fatalf("xray should stay empty %s", b2.Apply.Xray)
	}
	overlap := &db.Inbound{
		ServerID: srv.ID, Name: "overlap", Profile: ProfileWireGuard, Port: 51822,
		Enabled: true, LineKind: "direct", Settings: `{"network":"10.7.0.0/24","address":"10.7.0.1/24"}`,
	}
	if err := Normalize(overlap, nil); err != nil {
		t.Fatal(err)
	}
	if err := ValidateWireGuardNode(overlap, []*db.Inbound{created, overlap}); err == nil {
		t.Fatal("overlapping networks")
	}
	second := &db.Inbound{
		ServerID: srv.ID, Name: "wg2", Profile: ProfileWireGuard, Port: 51821,
		Enabled: true, LineKind: "direct",
		Settings: `{"network":"10.8.0.0/24","address":"10.8.0.1/24"}`,
	}
	if err := Normalize(second, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateInbound(d, second); err != nil {
		t.Fatal(err)
	}
	b3, err := Build(d, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Iface   string `json:"iface"`
		Conf    string `json:"conf"`
		Tunnels []struct {
			Iface string `json:"iface"`
			Conf  string `json:"conf"`
		} `json:"tunnels"`
	}
	if err := json.Unmarshal(b3.Apply.WireGuard, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Tunnels) != 2 || cfg.Iface != "likingwg0" || cfg.Tunnels[0].Iface != "likingwg0" || cfg.Tunnels[1].Iface != "likingwg1" {
		t.Fatalf("ifaces %+v", cfg.Tunnels)
	}
	if cfg.Conf != cfg.Tunnels[0].Conf {
		t.Fatal("legacy conf drifted from the first tunnel")
	}
	for i, tn := range cfg.Tunnels {
		if strings.Contains(tn.Conf, "FwMark") || strings.Contains(tn.Conf, "ip rule") || strings.Contains(tn.Conf, "AllowedIPs = 0.0.0.0/0") {
			t.Fatalf("tunnel %d not direct-shaped\n%s", i, tn.Conf)
		}
		if !strings.Contains(tn.Conf, "MASQUERADE") {
			t.Fatalf("tunnel %d missing nat\n%s", i, tn.Conf)
		}
	}
	again, err := Build(d, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(again.Apply.WireGuard) != string(b3.Apply.WireGuard) {
		t.Fatal("slots moved on the second build")
	}
}

// TestBuildWireGuardLegacyNodeStaysDown is the §3.1 gate: a stored node
// whose settings predate the direct mark (a dual-machine row) must not
// get a generated config — the agent downs leftovers instead.
func TestBuildWireGuardLegacyNodeStaysDown(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	srv, err := db.CreateServer(d, "cm", "203.0.113.8", "tok")
	if err != nil {
		t.Fatal(err)
	}
	priv, pub, err := GenerateWireGuardKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	exitPriv, exitPub, err := GenerateWireGuardKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	legacy := &db.Inbound{
		ServerID: srv.ID, Name: "legacy", Profile: ProfileWireGuard, Port: 51820,
		Enabled: true, LineKind: "direct",
		Settings: fmt.Sprintf(`{"network":"10.7.0.0/24","address":"10.7.0.1/24","exit_address":"10.7.0.2/32","exit_server_id":99,"private_key":%q,"public_key":%q,"exit_private_key":%q,"exit_public_key":%q}`,
			priv, pub, exitPriv, exitPub),
	}
	if _, err := db.CreateInbound(d, legacy); err != nil {
		t.Fatal(err)
	}
	b, err := Build(d, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b.Apply.WireGuard), "PrivateKey") || strings.Contains(string(b.Apply.WireGuard), "likingwg0.conf") {
		t.Fatalf("legacy node generated config\n%s", b.Apply.WireGuard)
	}
	var cfg struct {
		Tunnels []struct{ Conf string `json:"conf"` } `json:"tunnels"`
		Conf    string `json:"conf"`
	}
	if err := json.Unmarshal(b.Apply.WireGuard, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Conf != "" || len(cfg.Tunnels) != 0 {
		t.Fatalf("legacy tunnels %+v", cfg)
	}
}

// TestDirectNodesStayApart replaces the old hub rule-isolation test: two
// direct nodes on one machine share nothing — no policy rules at all,
// per-interface MSS tables, and neither conf names the other's network.
func TestDirectNodesStayApart(t *testing.T) {
	a := &db.Inbound{Name: "a", Profile: ProfileWireGuard, Port: 10433, LineKind: "direct", ServerHost: "203.0.113.8", Settings: `{"network":"10.7.0.0/24","address":"10.7.0.1/24"}`}
	b := &db.Inbound{Name: "b", Profile: ProfileWireGuard, Port: 10434, LineKind: "direct", Settings: `{"network":"10.8.0.0/24","address":"10.8.0.1/24"}`}
	if err := Normalize(a, nil); err != nil {
		t.Fatal(err)
	}
	if err := Normalize(b, nil); err != nil {
		t.Fatal(err)
	}
	confA, _, err := DirectConfig(a, nil)
	if err != nil {
		t.Fatal(err)
	}
	confB, _, err := DirectConfig(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(confA, "10.8.0.") || strings.Contains(confB, "10.7.0.") {
		t.Fatal("network leaked across direct nodes")
	}
	for _, conf := range []string{confA, confB} {
		if strings.Contains(conf, "ip rule") || !strings.Contains(conf, "liking_mss_%i") {
			t.Fatalf("not isolated\n%s", conf)
		}
	}
	downA := directPostDown(ParseSettings(a.Settings), a.Port)
	if strings.Contains(downA, "10.8.0.") {
		t.Fatalf("A postdown hits B\n%s", downA)
	}
}

func mustSettings(st Settings) string {
	b, err := json.Marshal(st)
	if err != nil {
		panic(err)
	}
	return string(b)
}
