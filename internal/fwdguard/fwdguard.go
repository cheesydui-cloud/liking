// Package fwdguard is the single rulebook for port-forward
// destination addresses, shared by the panel (corecfg.Normalize)
// and the agent (apply-time re-check). A port-forward turns a public
// listen port on an entry machine into a dial to an arbitrary
// host:port from that machine, so an unvalidated destination lets a
// user point the public port back at the entry machine itself
// (127.0.0.1 services), at the LAN behind it, or at the cloud
// metadata address. The rules live here exactly once; both sides
// call ValidateHost.
//
// Two levels:
//   - LevelStrict (user-built forwards): loopback, link-local,
//     unspecified and multicast are rejected, and so are private
//     (RFC1918 / ULA) and CGNAT (100.64/10) addresses.
//   - LevelAdmin (admin-built forwards): loopback, link-local,
//     unspecified and multicast are rejected; private addresses are
//     allowed because the admin is trusted and may legitimately
//     land on a LAN address.
//
// A hostname is resolved and every resulting address must pass;
// an unresolvable hostname is rejected. Resolution happens at
// check time on the checking machine, so a name that later
// re-resolves to a blocked address is a known residual (the agent
// re-check narrows the window to apply time).
package fwdguard

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
)

// Level is the strictness of a destination check.
type Level int

const (
	LevelAdmin Level = iota
	LevelStrict
)

// LookupIP resolves a hostname. It is a var so tests can stub DNS.
var LookupIP = net.LookupIP

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// blockedReason returns why an address may never be a forward
// destination at the given level, or "" when it is allowed.
func blockedReason(addr netip.Addr, level Level) string {
	addr = addr.Unmap()
	switch {
	case addr.IsLoopback():
		return "目标不能是本机地址（回环地址）"
	case addr.IsUnspecified():
		return "目标不能是未指定地址（0.0.0.0）"
	case addr.IsMulticast():
		return "目标不能是多播地址"
	case addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast():
		return "目标不能是链路本地或云元数据地址"
	}
	if level == LevelStrict {
		if addr.IsPrivate() || cgnatPrefix.Contains(addr) {
			return "目标不能是内网地址"
		}
	}
	return ""
}

// CheckIP validates one already-parsed address.
func CheckIP(addr netip.Addr, level Level) error {
	if reason := blockedReason(addr, level); reason != "" {
		return fmt.Errorf("%s：%s", reason, addr.String())
	}
	return nil
}

// ValidateHost validates a forward destination host: an IP literal
// is checked directly, a hostname is resolved and every answer
// must pass. An empty or unresolvable host is an error.
func ValidateHost(host string, level Level) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return fmt.Errorf("端口中转需要目标地址")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return CheckIP(addr, level)
	}
	ips, err := LookupIP(host)
	if err != nil || len(ips) == 0 {
		return fmt.Errorf("目标地址无法解析：%s", host)
	}
	for _, ip := range ips {
		addr, ok := netip.AddrFromSlice(ip)
		if !ok {
			return fmt.Errorf("目标地址无法解析：%s", host)
		}
		if err := CheckIP(addr, level); err != nil {
			return err
		}
	}
	return nil
}
