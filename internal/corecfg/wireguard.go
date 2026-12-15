package corecfg

import (
	"crypto/ecdh"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"liking/internal/db"
	"liking/internal/wsproto"
)

const (
	WGIface            = "likingwg0"
	WGDefaultNetwork   = "10.7.0.0/24"
	WGDefaultAddress   = "10.7.0.1/24"
	WGDefaultMTU       = 1280
	WGDefaultKeepalive = 25
	WGDefaultFwMark    = 51820
	WGDefaultTable     = 100
	WGClientDNS        = "1.1.1.1"
	WGProbeAddress     = "192.0.2.1/32"
	wgClientStart      = 10

	// WGModeDirect marks a settings blob as a single-machine direct-exit
	// node (v0.13.0+). The retired dual-machine model has no mark: a node
	// without it never gets a generated config, so a legacy row can never
	// silently start running as a direct node.
	WGModeDirect = "direct"
)

func GenerateWireGuardKeyPair() (priv, pub string, err error) {
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return "", "", err
	}
	return wgKeypair(raw)
}

func wireGuardPublic(priv string) (string, error) {
	_, pub, err := wgKeypair(mustWGRaw(priv))
	return pub, err
}

func wgKeypair(raw []byte) (priv, pub string, err error) {
	if len(raw) != 32 {
		return "", "", fmt.Errorf("WireGuard 私钥无效")
	}
	clamped := clampWG(raw)
	key, err := ecdh.X25519().NewPrivateKey(clamped)
	if err != nil {
		return "", "", fmt.Errorf("WireGuard 私钥无效")
	}
	return base64.StdEncoding.EncodeToString(clamped),
		base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

func mustWGRaw(priv string) []byte {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(priv))
	if err != nil || len(b) != 32 {
		return nil
	}
	return b
}

func clampWG(b []byte) []byte {
	out := make([]byte, 32)
	copy(out, b)
	out[0] &= 248
	out[31] &= 127
	out[31] |= 64
	return out
}

func normalizeWireGuard(st Settings) error {
	network := strings.TrimSpace(st.String("network"))
	if network == "" {
		network = WGDefaultNetwork
	}
	address := strings.TrimSpace(st.String("address"))
	if address == "" {
		address = WGDefaultAddress
	}
	netIP, err := parseWGCIDR(network, "隧道网段")
	if err != nil {
		return err
	}
	prefix, bits := netIP.Mask.Size()
	if bits != 32 || prefix < 16 || prefix > 30 {
		return fmt.Errorf("隧道网段要在 /16 到 /30 之间")
	}
	localIP, err := parseWGCIDR(address, "本机地址")
	if err != nil {
		return err
	}
	if !netIP.Contains(localIP.IP) || !samePrefix(netIP, localIP) {
		return fmt.Errorf("本机地址的掩码要覆盖隧道网段，例如 10.7.0.1/24")
	}
	// Legacy dual-machine keys (exit_address, exit_server_id,
	// exit_private_key, exit_public_key) are read-tolerated only: they are
	// no longer generated, validated, or used, and are left in the blob
	// untouched so an old row still parses.
	st["network"] = network
	st["address"] = address
	st["wg_mode"] = WGModeDirect
	st["mtu"] = clampInt(st.Int("mtu", WGDefaultMTU), 1280, 1500, WGDefaultMTU)
	st["keepalive"] = clampInt(st.Int("keepalive", WGDefaultKeepalive), 0, 65535, WGDefaultKeepalive)
	st["fwmark"] = clampInt(st.Int("fwmark", WGDefaultFwMark), 1, 0xffffffff, WGDefaultFwMark)
	st["route_table"] = clampInt(st.Int("route_table", WGDefaultTable), 1, 0xffffffff, WGDefaultTable)
	if err := fillWGKey(st, "private_key", "public_key"); err != nil {
		return err
	}
	if strings.TrimSpace(st.String("probe_address")) == "" {
		st["probe_address"] = WGProbeAddress
	}
	if err := fillWGKey(st, "probe_private_key", "probe_public_key"); err != nil {
		return err
	}
	return nil
}

// wgIsDirect reports whether a settings blob carries the single-machine
// direct mark. Unmarked (legacy dual-machine) nodes never generate config.
func wgIsDirect(st Settings) bool {
	return strings.TrimSpace(st.String("wg_mode")) == WGModeDirect
}

func clampInt(n, min, max, def int) int {
	if n < min || n > max {
		return def
	}
	return n
}

func fillWGKey(st Settings, privKey, pubKey string) error {
	priv := strings.TrimSpace(st.String(privKey))
	if priv == "" {
		priv, pub, err := GenerateWireGuardKeyPair()
		if err != nil {
			return err
		}
		st[privKey] = priv
		st[pubKey] = pub
		return nil
	}
	stored, pub, err := wgKeypair(mustWGRaw(priv))
	if err != nil {
		return err
	}
	st[privKey] = stored
	st[pubKey] = pub
	return nil
}

func parseWGCIDR(s, label string) (*net.IPNet, error) {
	ip, n, err := net.ParseCIDR(strings.TrimSpace(s))
	if err != nil || ip.To4() == nil || n == nil {
		return nil, fmt.Errorf("%s要写成 IPv4 网段，例如 10.7.0.1/24", label)
	}
	n.IP = ip.To4()
	return n, nil
}

func samePrefix(network, addr *net.IPNet) bool {
	a, _ := network.Mask.Size()
	b, _ := addr.Mask.Size()
	return a == b
}

// AssignFreshWireGuardNet gives a new node the next free /24 when the
// submitted network is empty or already used. An edit keeps its network.
// A free network the operator typed is left alone, including its addresses.
func AssignFreshWireGuardNet(in *db.Inbound, all []*db.Inbound) error {
	if in == nil || in.ID != 0 || in.Profile != ProfileWireGuard {
		return nil
	}
	st := ParseSettings(in.Settings)
	var used []string
	for _, other := range all {
		if other == nil || other.Profile != ProfileWireGuard || other.ID == in.ID {
			continue
		}
		n := strings.TrimSpace(ParseSettings(other.Settings).String("network"))
		if n == "" {
			n = WGDefaultNetwork
		}
		used = append(used, n)
	}
	current := strings.TrimSpace(st.String("network"))
	if current == "" {
		current = WGDefaultNetwork
	}
	cur, err := parseWGCIDR(current, "隧道网段")
	if err != nil {
		return err
	}
	if !wgOverlapsAny(cur, usedNets(used)) {
		return nil
	}
	network, address, err := NextWireGuardNet(used)
	if err != nil {
		return err
	}
	st["network"] = network
	st["address"] = address
	raw, err := st.Marshal()
	if err != nil {
		return err
	}
	in.Settings = raw
	return nil
}

// NextWireGuardNet returns the first free 10.7.0.0/24, 10.8.0.0/24, …
// The node's own address is .1 with the same prefix.
func NextWireGuardNet(used []string) (network, address string, err error) {
	taken := usedNets(used)
	for oct := 7; oct <= 255; oct++ {
		base := net.IPv4(10, byte(oct), 0, 0).To4()
		cand := &net.IPNet{IP: base, Mask: net.CIDRMask(24, 32)}
		if wgOverlapsAny(cand, taken) {
			continue
		}
		return base.String() + "/24", addWGIP(base, 1).String() + "/24", nil
	}
	return "", "", fmt.Errorf("没有空的隧道网段")
}

func usedNets(used []string) []*net.IPNet {
	var nets []*net.IPNet
	for _, s := range used {
		n, err := parseWGCIDR(s, "隧道网段")
		if err != nil {
			continue
		}
		nets = append(nets, n)
	}
	return nets
}

func wgOverlapsAny(n *net.IPNet, used []*net.IPNet) bool {
	if n == nil {
		return false
	}
	for _, other := range used {
		if other == nil {
			continue
		}
		if n.Contains(other.IP) || other.Contains(n.IP) {
			return true
		}
	}
	return false
}

func NewWireGuardClient(u *db.User, in *db.Inbound, existing []*db.Client) (*db.Client, error) {
	if u == nil || in == nil || in.Profile != ProfileWireGuard {
		return nil, fmt.Errorf("不是 WireGuard 节点")
	}
	st := ParseSettings(in.Settings)
	addr, err := allocateWGAddr(st, existing)
	if err != nil {
		return nil, err
	}
	priv, pub, err := GenerateWireGuardKeyPair()
	if err != nil {
		return nil, err
	}
	return &db.Client{
		InboundID: in.ID,
		UserID:    u.ID,
		Email:     db.EmailFor(u.ID, in.ID),
		UUID:      addr,
		Password:  priv,
		Username:  pub,
		Enabled:   true,
	}, nil
}

func allocateWGAddr(st Settings, existing []*db.Client) (string, error) {
	network, err := parseWGCIDR(nz(st.String("network"), WGDefaultNetwork), "隧道网段")
	if err != nil {
		return "", err
	}
	reserved := map[string]bool{}
	if local, err := parseWGCIDR(nz(st.String("address"), WGDefaultAddress), "本机地址"); err == nil {
		reserved[local.IP.String()] = true
	}
	used := map[string]bool{}
	for _, c := range existing {
		if c == nil {
			continue
		}
		if ip := wgHost(c.UUID); ip != "" {
			used[ip] = true
		}
	}
	ones, bits := network.Mask.Size()
	width := bits - ones
	if width < 2 || width > 16 {
		return "", fmt.Errorf("隧道网段要在 /16 到 /30 之间")
	}
	total := 1 << uint(width)
	base := network.IP.Mask(network.Mask).To4()
	start := wgClientStart
	if start >= total-1 {
		start = 1
	}
	for step := 0; step < total; step++ {
		off := (start + step) % total
		if off == 0 || off == total-1 {
			continue
		}
		ip := addWGIP(base, off)
		if ip == nil || !network.Contains(ip) {
			continue
		}
		s := ip.String()
		if reserved[s] || used[s] {
			continue
		}
		return s + "/32", nil
	}
	return "", fmt.Errorf("隧道网段里没有空地址")
}

func addWGIP(base net.IP, off int) net.IP {
	b := base.To4()
	if b == nil {
		return nil
	}
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	n += uint32(off)
	return net.IPv4(byte(n>>24), byte(n>>16), byte(n>>8), byte(n)).To4()
}

func wgHost(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if ip, _, err := net.ParseCIDR(s); err == nil && ip.To4() != nil {
		return ip.To4().String()
	}
	if ip := net.ParseIP(s); ip != nil && ip.To4() != nil {
		return ip.To4().String()
	}
	return ""
}

type wgPeer struct {
	PublicKey  string
	AllowedIPs string
	Email      string
}

// ValidateWireGuardNode is the create/update-time check left after the
// dual-machine retirement: tunnel networks on one machine must not
// overlap. (The old exit-occupancy checks went away with the exit role.)
func ValidateWireGuardNode(in *db.Inbound, all []*db.Inbound) error {
	if in == nil || in.Profile != ProfileWireGuard {
		return nil
	}
	return checkWGNetworks(sameServerWG(in, all))
}

func sameServerWG(in *db.Inbound, all []*db.Inbound) []*db.Inbound {
	if in == nil {
		return nil
	}
	out := []*db.Inbound{in}
	for _, other := range all {
		if other == nil || other.ID == in.ID || other.ServerID != in.ServerID {
			continue
		}
		out = append(out, other)
	}
	return out
}

func persistWGProbe(d *sql.DB, in *db.Inbound) error {
	if d == nil || in == nil || in.ID == 0 || in.Profile != ProfileWireGuard {
		return nil
	}
	st := ParseSettings(in.Settings)
	if st.String("probe_private_key") != "" && st.String("probe_public_key") != "" && st.String("probe_address") != "" {
		return nil
	}
	if strings.TrimSpace(st.String("probe_address")) == "" {
		st["probe_address"] = WGProbeAddress
	}
	if err := fillWGKey(st, "probe_private_key", "probe_public_key"); err != nil {
		return err
	}
	raw, err := st.Marshal()
	if err != nil {
		return err
	}
	in.Settings = raw
	return db.UpdateInbound(d, in)
}

func buildWireGuard(d *sql.DB, serverID int64, ins []*db.Inbound, all []*db.Inbound, clients map[int64][]*db.Client) (*wsproto.WireGuardConfig, error) {
	var found []*db.Inbound
	var direct []*db.Inbound
	for _, in := range ins {
		if in == nil || in.Profile != ProfileWireGuard {
			continue
		}
		found = append(found, in)
		// Only direct-marked nodes generate config. A legacy dual-machine
		// row (no wg_mode) is deliberately left out: its tunnels are
		// downed by the agent's leftover cleanup instead of being run
		// under the wrong model.
		if in.Enabled && wgIsDirect(ParseSettings(in.Settings)) {
			direct = append(direct, in)
		}
	}
	if len(direct) > 0 {
		if err := checkWGNetworks(direct); err != nil {
			return nil, err
		}
		if err := assignWGSlots(d, direct); err != nil {
			return nil, err
		}
		sort.Slice(direct, func(i, j int) bool {
			if direct[i].ID != direct[j].ID {
				return direct[i].ID < direct[j].ID
			}
			return direct[i].Port < direct[j].Port
		})
		seenPort := map[int]bool{}
		var tunnels []wsproto.WireGuardTunnel
		for _, in := range direct {
			if seenPort[in.Port] {
				return nil, fmt.Errorf("这台机器上的 WireGuard 端口不能相同")
			}
			seenPort[in.Port] = true
			conf, peers, err := DirectConfig(in, clients[in.ID])
			if err != nil {
				return nil, err
			}
			iface := strings.TrimSpace(ParseSettings(in.Settings).String("iface"))
			if !validWGIfaceName(iface) {
				iface = WGIface
			}
			tunnels = append(tunnels, wsproto.WireGuardTunnel{
				Iface: iface,
				Conf:  conf,
				Peers: wgClientPeers(peers),
			})
		}
		return packWG(tunnels), nil
	}
	if len(found) > 0 {
		return &wsproto.WireGuardConfig{Iface: WGIface}, nil
	}
	return nil, nil
}

// assignWGSlots gives each enabled node a stable interface, fwmark, and route
// table. A node that already has iface keeps it, so the first tunnel stays
// likingwg0 / 51820 / 100. Tables 253–255 are reserved by Linux.
func assignWGSlots(d *sql.DB, enabled []*db.Inbound) error {
	if len(enabled) > 20 {
		return fmt.Errorf("一台机器最多 20 条 WireGuard")
	}
	sorted := append([]*db.Inbound(nil), enabled...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].ID != sorted[j].ID {
			return sorted[i].ID < sorted[j].ID
		}
		return sorted[i].Port < sorted[j].Port
	})
	usedIface := map[string]bool{}
	usedMark := map[int]bool{}
	usedTable := map[int]bool{}
	type slotRow struct {
		in      *db.Inbound
		st      Settings
		slotted bool
	}
	rows := make([]slotRow, 0, len(sorted))
	for _, in := range sorted {
		st := ParseSettings(in.Settings)
		iface := strings.TrimSpace(st.String("iface"))
		mark := st.Int("fwmark", WGDefaultFwMark)
		table := st.Int("route_table", WGDefaultTable)
		// iface is the claim. Normalize writes the same default mark and table
		// onto every new node, so those numbers are not a claim by themselves.
		if validWGIfaceName(iface) && !usedIface[iface] && mark >= 1 && !usedMark[mark] && table >= 1 && table <= 252 && !usedTable[table] {
			usedIface[iface] = true
			usedMark[mark] = true
			usedTable[table] = true
			rows = append(rows, slotRow{in: in, st: st, slotted: true})
			continue
		}
		rows = append(rows, slotRow{in: in, st: st})
	}
	next := 0
	alloc := func() (string, int, int, error) {
		for next < 64 {
			iface := fmt.Sprintf("likingwg%d", next)
			mark := WGDefaultFwMark + next
			table := WGDefaultTable + next
			next++
			if usedIface[iface] || usedMark[mark] || usedTable[table] || table > 252 {
				continue
			}
			usedIface[iface] = true
			usedMark[mark] = true
			usedTable[table] = true
			return iface, mark, table, nil
		}
		return "", 0, 0, fmt.Errorf("这台入口没有空的 WireGuard 接口")
	}
	for i := range rows {
		if rows[i].slotted {
			continue
		}
		iface, mark, table, err := alloc()
		if err != nil {
			return err
		}
		rows[i].st["iface"] = iface
		rows[i].st["fwmark"] = mark
		rows[i].st["route_table"] = table
		raw, err := rows[i].st.Marshal()
		if err != nil {
			return err
		}
		if raw == rows[i].in.Settings {
			continue
		}
		rows[i].in.Settings = raw
		if d != nil && rows[i].in.ID != 0 {
			if err := db.UpdateInbound(d, rows[i].in); err != nil {
				return err
			}
		}
	}
	return nil
}

func validWGIfaceName(s string) bool {
	s = strings.TrimSpace(s)
	rest, ok := strings.CutPrefix(s, "likingwg")
	if !ok || rest == "" || (len(rest) > 1 && rest[0] == '0') {
		return false
	}
	n, err := strconv.Atoi(rest)
	return err == nil && n >= 0 && n < 64 && fmt.Sprintf("likingwg%d", n) == s
}

func checkWGNetworks(ins []*db.Inbound) error {
	var nets []*net.IPNet
	for _, in := range ins {
		if in == nil || !in.Enabled || in.Profile != ProfileWireGuard {
			continue
		}
		n, err := wgNetOf(in)
		if err != nil {
			return err
		}
		if wgOverlapsAny(n, nets) {
			return fmt.Errorf("这台机器上的隧道网段不能重叠")
		}
		nets = append(nets, n)
	}
	return nil
}

func wgNetOf(in *db.Inbound) (*net.IPNet, error) {
	raw := strings.TrimSpace(ParseSettings(in.Settings).String("network"))
	if raw == "" {
		raw = WGDefaultNetwork
	}
	return parseWGCIDR(raw, "隧道网段")
}

func packWG(tunnels []wsproto.WireGuardTunnel) *wsproto.WireGuardConfig {
	if len(tunnels) == 0 {
		return &wsproto.WireGuardConfig{Iface: WGIface}
	}
	iface := strings.TrimSpace(tunnels[0].Iface)
	if iface == "" {
		iface = WGIface
	}
	return &wsproto.WireGuardConfig{
		Iface:   iface,
		Conf:    tunnels[0].Conf,
		Peers:   append([]wsproto.WireGuardPeer(nil), tunnels[0].Peers...),
		Tunnels: tunnels,
	}
}

func wgClientPeers(peers []wgPeer) []wsproto.WireGuardPeer {
	var out []wsproto.WireGuardPeer
	for _, p := range peers {
		if p.Email == "" {
			continue
		}
		out = append(out, wsproto.WireGuardPeer{PublicKey: p.PublicKey, Email: p.Email})
	}
	return out
}

// DirectConfig builds the single-machine direct-exit tunnel config: the
// node lives on this machine, users connect to this machine, and their
// traffic leaves through this machine's own default route (PostUp
// MASQUERADE). There is no second machine and no policy routing: PostUp
// touches only this interface (its own rp_filter, its own route, FORWARD
// lines for %i, a source-scoped NAT rule), and PostDown removes exactly
// what PostUp added.
func DirectConfig(in *db.Inbound, clients []*db.Client) (string, []wgPeer, error) {
	if in == nil || in.Profile != ProfileWireGuard {
		return "", nil, fmt.Errorf("不是 WireGuard 节点")
	}
	st := ParseSettings(in.Settings)
	if err := normalizeWireGuard(cloneSettings(st)); err != nil {
		return "", nil, err
	}
	if st.String("private_key") == "" {
		return "", nil, fmt.Errorf("WireGuard 密钥还没生成")
	}
	var users []*db.Client
	for _, c := range clients {
		if c == nil || !c.Enabled || IsRelayEmail(c.Email) {
			continue
		}
		users = append(users, c)
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Email < users[j].Email })
	var peers []wgPeer
	for _, c := range users {
		addr := strings.TrimSpace(c.UUID)
		if wgHost(addr) == "" || strings.TrimSpace(c.Username) == "" {
			return "", nil, fmt.Errorf("用户 %s 还没有 WireGuard 地址或公钥", c.Email)
		}
		peers = append(peers, wgPeer{PublicKey: strings.TrimSpace(c.Username), AllowedIPs: addr, Email: c.Email})
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\nAddress = %s\nListenPort = %d\nMTU = %d\nTable = off\n",
		st.String("private_key"), st.String("address"), in.Port, st.Int("mtu", WGDefaultMTU))
	fmt.Fprintf(&b, "PostUp = %s\nPostDown = %s\n", directPostUp(st, in.Port), directPostDown(st, in.Port))
	for _, p := range peers {
		// The comment is not a WireGuard key. A restarted agent reads it from
		// the on-disk conf and can still name the peer after its memory map is gone.
		fmt.Fprintf(&b, "\n[Peer]\n# liking-email=%s\nPublicKey = %s\nAllowedIPs = %s\n", p.Email, p.PublicKey, p.AllowedIPs)
	}
	if pub, addr := strings.TrimSpace(st.String("probe_public_key")), strings.TrimSpace(st.String("probe_address")); pub != "" && addr != "" {
		fmt.Fprintf(&b, "\n[Peer]\nPublicKey = %s\nAllowedIPs = %s\n", pub, addr)
	}
	return b.String(), peers, nil
}

// directPostUp wires one tunnel for direct exit on this machine. rp_filter
// is relaxed on the WG interface only (loose mode): the machine's other
// interfaces keep the system setting — the retired hub PostUp zeroed
// rp_filter on every interface in the machine.
func directPostUp(st Settings, port int) string {
	network := strings.TrimSpace(st.String("network"))
	var b strings.Builder
	b.WriteString("sysctl -w net.ipv4.ip_forward=1; ")
	b.WriteString("sysctl -w net.ipv4.conf.%i.rp_filter=2; ")
	fmt.Fprintf(&b, "ip route replace %s dev %%i; ", network)
	b.WriteString("iptables -C FORWARD -i %i -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -i %i -j ACCEPT; ")
	b.WriteString("iptables -C FORWARD -o %i -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -o %i -j ACCEPT; ")
	fmt.Fprintf(&b, "iface=$(ip route show default | awk '{print $5; exit}'); iptables -t nat -C POSTROUTING -s %s -o \"$iface\" -j MASQUERADE 2>/dev/null || iptables -t nat -A POSTROUTING -s %s -o \"$iface\" -j MASQUERADE; ", network, network)
	b.WriteString(directMSSUp(st))
	b.WriteString(wgTCPAllowUp(port))
	b.WriteString(wgUDPAllowUp(port))
	return b.String()
}

// directPostDown removes exactly what directPostUp added. The rp_filter
// sysctl needs no restore: the node under conf.<iface> disappears with
// the interface itself.
func directPostDown(st Settings, port int) string {
	network := strings.TrimSpace(st.String("network"))
	var b strings.Builder
	fmt.Fprintf(&b, "ip route del %s dev %%i 2>/dev/null || true; ", network)
	b.WriteString("iptables -D FORWARD -i %i -j ACCEPT 2>/dev/null || true; ")
	b.WriteString("iptables -D FORWARD -o %i -j ACCEPT 2>/dev/null || true; ")
	fmt.Fprintf(&b, "iface=$(ip route show default | awk '{print $5; exit}'); iptables -t nat -D POSTROUTING -s %s -o \"$iface\" -j MASQUERADE 2>/dev/null || true; ", network)
	b.WriteString(directMSSDown(st))
	b.WriteString(wgTCPAllowDown(port))
	b.WriteString(wgUDPAllowDown(port))
	return b.String()
}


// wgTCPAllowUp lets a delay-test SYN reach the accept-and-close listener.
// The provider may still drop TCP before it arrives. Failure must not take
// the tunnel down, so every clause ends with || true.
func wgTCPAllowUp(port int) string {
	if port < 1 || port > 65535 {
		return ""
	}
	return fmt.Sprintf("; iptables -C INPUT -p tcp --dport %d -j ACCEPT 2>/dev/null || iptables -I INPUT 1 -p tcp --dport %d -j ACCEPT 2>/dev/null || true", port, port)
}

func wgUDPAllowUp(port int) string {
	if port < 1 || port > 65535 {
		return ""
	}
	return fmt.Sprintf("; iptables -C INPUT -p udp --dport %d -j ACCEPT 2>/dev/null || iptables -I INPUT 1 -p udp --dport %d -j ACCEPT 2>/dev/null || true", port, port)
}

func wgUDPAllowDown(port int) string {
	if port < 1 || port > 65535 {
		return ""
	}
	return fmt.Sprintf("; iptables -D INPUT -p udp --dport %d -j ACCEPT 2>/dev/null || true", port)
}

func wgTCPAllowDown(port int) string {
	if port < 1 || port > 65535 {
		return ""
	}
	return fmt.Sprintf("; iptables -D INPUT -p tcp --dport %d -j ACCEPT 2>/dev/null || true", port)
}

func wgMSS(st Settings) int {
	mtu := st.Int("mtu", WGDefaultMTU)
	if mtu < 1280 || mtu > 1500 {
		mtu = WGDefaultMTU
	}
	mss := mtu - 40
	if mss < 536 {
		mss = 536
	}
	return mss
}

// directMSSUp uses one nft table per interface. A shared table would be
// deleted when a second tunnel's PostDown runs.
func directMSSUp(st Settings) string {
	return wgMSSUpTable(st, "liking_mss_%i")
}

func directMSSDown(st Settings) string {
	return wgMSSDownTable(st, "liking_mss_%i")
}

func wgMSSUpTable(st Settings, table string) string {
	mss := wgMSS(st)
	return "modprobe xt_TCPMSS 2>/dev/null || true; modprobe iptable_mangle 2>/dev/null || true; " +
		wgMSSClamp("i", "iifname", mss, table) + "; " + wgMSSClamp("o", "oifname", mss, table)
}

// wgMSSClamp loads the TCPMSS target when it can. A missing module used to be
// hidden by `|| true`, so the tunnel stayed up and large TCP stalled after a
// few KB. nft is the fallback, and a failure still must not take the tunnel down.
func wgMSSClamp(iptFlag, nftDir string, mss int, table string) string {
	return fmt.Sprintf(
		"iptables -t mangle -C FORWARD -%s %%i -p tcp -m tcp --tcp-flags SYN,RST SYN -j TCPMSS --set-mss %d 2>/dev/null || iptables -t mangle -I FORWARD 1 -%s %%i -p tcp -m tcp --tcp-flags SYN,RST SYN -j TCPMSS --set-mss %d 2>/dev/null || { nft list table ip %s >/dev/null 2>&1 || nft add table ip %s; nft list chain ip %s forward >/dev/null 2>&1 || nft add chain ip %s forward '{ type filter hook forward priority mangle; policy accept; }'; nft list chain ip %s forward 2>/dev/null | grep -q '%s \"%%i\"' || nft add rule ip %s forward %s \"%%i\" tcp flags syn tcp option maxseg size set %d; } || true",
		iptFlag, mss, iptFlag, mss, table, table, table, table, table, nftDir, table, nftDir, mss,
	)
}

func wgMSSDownTable(st Settings, table string) string {
	mss := wgMSS(st)
	return fmt.Sprintf(
		"iptables -t mangle -D FORWARD -i %%i -p tcp -m tcp --tcp-flags SYN,RST SYN -j TCPMSS --set-mss %d 2>/dev/null || true; iptables -t mangle -D FORWARD -o %%i -p tcp -m tcp --tcp-flags SYN,RST SYN -j TCPMSS --set-mss %d 2>/dev/null || true; nft delete table ip %s 2>/dev/null || true",
		mss, mss, table,
	)
}

// WGEndpoint resolves the endpoint a user's WireGuard client should dial
// for one node: the per-user override (clients.wg_dial_host, written by the
// admin or the user into the same field) wins as a whole — host and, when
// present, port; a host-only override keeps the node port. With no usable
// override it falls back to the instance public address and the node port.
// Every WG client output (URI / Clash / sing-box / .conf) goes through
// here so the four formats can never disagree about the endpoint.
func WGEndpoint(in *db.Inbound, c *db.Client) (string, int) {
	if in == nil {
		return "", 0
	}
	if c != nil {
		if host, port, ok := SplitWGDialHost(c.WGDialHost); ok {
			if port == 0 {
				port = in.Port
			}
			return host, port
		}
	}
	return ShareHost(in), in.Port
}

// wgGuideHeader renders a package guide as a .conf comment block: every
// line prefixed with "# ", a blank line before [Interface]. An empty (or
// whitespace-only) guide renders nothing, so guide-less output stays
// byte-identical to the pre-guide format.
func wgGuideHeader(guide string) string {
	g := strings.TrimSpace(strings.ReplaceAll(guide, "\r\n", "\n"))
	if g == "" {
		return ""
	}
	var b strings.Builder
	for _, line := range strings.Split(g, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			b.WriteString("#\n")
		} else {
			fmt.Fprintf(&b, "# %s\n", line)
		}
	}
	b.WriteString("\n")
	return b.String()
}

// WireGuardClientConf builds the user's .conf. guide is the user-visible
// usage instructions of the user's package ("" for none); callers resolve
// it through db.UserPackageGuide so all four call sites emit the same
// header. The guide is assembled at generation time, never cached.
func WireGuardClientConf(in *db.Inbound, c *db.Client, guide string) (string, error) {
	if in == nil || c == nil {
		return "", fmt.Errorf("missing inbound/client")
	}
	host, port := WGEndpoint(in, c)
	if host == "" {
		return "", fmt.Errorf("服务器未填写公开地址")
	}
	st := ParseSettings(in.Settings)
	if strings.TrimSpace(c.Password) == "" || strings.TrimSpace(c.UUID) == "" || st.String("public_key") == "" {
		return "", fmt.Errorf("WireGuard 客户端还没有密钥")
	}
	var b strings.Builder
	b.WriteString(wgGuideHeader(guide))
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\nAddress = %s\nDNS = %s\nMTU = %d\n",
		strings.TrimSpace(c.Password), strings.TrimSpace(c.UUID), WGClientDNS, st.Int("mtu", WGDefaultMTU))
	fmt.Fprintf(&b, "\n[Peer]\nPublicKey = %s\nEndpoint = %s\nAllowedIPs = 0.0.0.0/0\nPersistentKeepalive = %d\n",
		st.String("public_key"), hostPort(host, port), st.Int("keepalive", WGDefaultKeepalive))
	return b.String(), nil
}

func wireGuardShareURI(in *db.Inbound, c *db.Client) (string, error) {
	host, port := WGEndpoint(in, c)
	st := ParseSettings(in.Settings)
	if strings.TrimSpace(c.Password) == "" || strings.TrimSpace(c.UUID) == "" || st.String("public_key") == "" {
		return "", fmt.Errorf("WireGuard 客户端还没有密钥")
	}
	q := url.Values{}
	q.Set("publickey", st.String("public_key"))
	q.Set("address", strings.TrimSpace(c.UUID))
	q.Set("mtu", strconv.Itoa(st.Int("mtu", WGDefaultMTU)))
	q.Set("keepalive", strconv.Itoa(st.Int("keepalive", WGDefaultKeepalive)))
	name := url.QueryEscape(in.Name)
	return fmt.Sprintf("wireguard://%s@%s?%s#%s", url.User(strings.TrimSpace(c.Password)).String(), hostPort(host, port), q.Encode(), name), nil
}

func cloneSettings(st Settings) Settings {
	out := Settings{}
	for k, v := range st {
		out[k] = v
	}
	return out
}
