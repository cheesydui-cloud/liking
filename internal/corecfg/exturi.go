package corecfg

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// External share-link conversion (v0.12.0). The admin self-use page can
// pull nodes from an external panel's subscription URL (kids). Those
// nodes arrive as bare share URIs; the URI subscription format passes
// them through untouched, but the Clash and sing-box formats need
// structured proxies. This file converts a parsed ShareTarget (and
// VMess links, which ParseShareURI does not accept) into both formats.
// Protocols outside vless / ss / trojan / socks5 / vmess are NOT
// converted: callers skip them in the structured formats and keep them
// in the URI format only.

// ShareSingboxOutbound is the exported form of singShareOutbound for
// subscription assembly outside the chain-exit path.
func ShareSingboxOutbound(tag string, t *ShareTarget) (map[string]any, error) {
	return singShareOutbound(tag, t)
}

// ShareClashYAML renders one Clash proxy entry for a parsed share
// target, mirroring the field choices ClashProxyYAML makes for the
// panel's own inbounds.
func ShareClashYAML(t *ShareTarget, name string) (string, error) {
	if t == nil || t.Host == "" || t.Port < 1 {
		return "", fmt.Errorf("链接缺少主机或端口")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  - name: %s\n    server: %s\n    port: %d\n", yq(name), yq(t.Host), t.Port)
	switch t.Scheme {
	case "vless":
		if t.UUID == "" {
			return "", fmt.Errorf("VLESS 链接缺少 UUID")
		}
		b.WriteString("    type: vless\n")
		fmt.Fprintf(&b, "    uuid: %s\n", yq(t.UUID))
		netw := t.Network
		if netw == "" {
			netw = "tcp"
		}
		fmt.Fprintf(&b, "    network: %s\n", yq(netw))
		b.WriteString("    udp: true\n")
		if t.Flow != "" {
			fmt.Fprintf(&b, "    flow: %s\n", yq(t.Flow))
		}
		switch t.Security {
		case "tls":
			b.WriteString("    tls: true\n")
			writeShareClashTLS(&b, t)
		case "reality":
			b.WriteString("    tls: true\n")
			writeShareClashTLS(&b, t)
			b.WriteString("    reality-opts:\n")
			fmt.Fprintf(&b, "      public-key: %s\n", yq(t.PublicKey))
			fmt.Fprintf(&b, "      short-id: %s\n", yq(t.ShortID))
		}
		writeShareClashTransport(&b, t)
	case "trojan":
		if t.Password == "" {
			return "", fmt.Errorf("Trojan 链接缺少密码")
		}
		b.WriteString("    type: trojan\n")
		fmt.Fprintf(&b, "    password: %s\n", yq(t.Password))
		b.WriteString("    udp: true\n")
		sni := t.SNI
		if sni == "" {
			sni = t.Host
		}
		fmt.Fprintf(&b, "    sni: %s\n", yq(sni))
		fmt.Fprintf(&b, "    client-fingerprint: %s\n", yq(nz(t.Fingerprint, DefaultFingerprint)))
		if t.AllowInsecure {
			b.WriteString("    skip-cert-verify: true\n")
		}
		writeShareClashTransport(&b, t)
	case "ss":
		if t.Method == "" || t.Password == "" {
			return "", fmt.Errorf("SS 链接缺少加密或密码")
		}
		b.WriteString("    type: ss\n")
		fmt.Fprintf(&b, "    cipher: %s\n", yq(t.Method))
		fmt.Fprintf(&b, "    password: %s\n", yq(t.Password))
		b.WriteString("    udp: true\n")
	case "socks", "socks5", "socks5h":
		b.WriteString("    type: socks5\n")
		if t.User != "" {
			fmt.Fprintf(&b, "    username: %s\n", yq(t.User))
		}
		if t.Password != "" {
			fmt.Fprintf(&b, "    password: %s\n", yq(t.Password))
		}
		b.WriteString("    udp: true\n")
	default:
		return "", fmt.Errorf("暂不支持 %s 链接转 Clash", t.Scheme)
	}
	return b.String(), nil
}

func writeShareClashTLS(b *strings.Builder, t *ShareTarget) {
	sni := t.SNI
	if sni == "" {
		sni = t.Host
	}
	fmt.Fprintf(b, "    servername: %s\n", yq(sni))
	fmt.Fprintf(b, "    client-fingerprint: %s\n", yq(nz(t.Fingerprint, DefaultFingerprint)))
	if len(t.ALPN) > 0 {
		b.WriteString("    alpn:\n")
		for _, a := range t.ALPN {
			fmt.Fprintf(b, "      - %s\n", yq(a))
		}
	}
	if t.AllowInsecure {
		b.WriteString("    skip-cert-verify: true\n")
	}
}

func writeShareClashTransport(b *strings.Builder, t *ShareTarget) {
	switch t.Network {
	case "ws":
		b.WriteString("    ws-opts:\n")
		fmt.Fprintf(b, "      path: %s\n", yq(nz(t.Path, "/")))
		if t.HostHeader != "" {
			b.WriteString("      headers:\n")
			fmt.Fprintf(b, "        Host: %s\n", yq(t.HostHeader))
		}
	case "grpc":
		b.WriteString("    grpc-opts:\n")
		fmt.Fprintf(b, "      grpc-service-name: %s\n", yq(t.ServiceName))
	case "xhttp":
		b.WriteString("    xhttp-opts:\n")
		fmt.Fprintf(b, "      path: %s\n", yq(t.Path))
		if t.Mode != "" {
			fmt.Fprintf(b, "      mode: %s\n", yq(t.Mode))
		}
		if t.HostHeader != "" {
			fmt.Fprintf(b, "      host: %s\n", yq(t.HostHeader))
		}
	case "http":
		b.WriteString("    http-opts:\n")
		if t.Path != "" {
			b.WriteString("      path:\n")
			fmt.Fprintf(b, "        - %s\n", yq(t.Path))
		}
		if t.HostHeader != "" {
			b.WriteString("      headers:\n        Host:\n")
			fmt.Fprintf(b, "          - %s\n", yq(t.HostHeader))
		}
	case "httpupgrade":
		b.WriteString("    ws-opts:\n")
		fmt.Fprintf(b, "      path: %s\n", yq(nz(t.Path, "/")))
		if t.HostHeader != "" {
			b.WriteString("      headers:\n")
			fmt.Fprintf(b, "        Host: %s\n", yq(t.HostHeader))
		}
		b.WriteString("      v2ray-http-upgrade: true\n")
	}
}

// VMessTarget is a parsed vmess:// link (base64 JSON payload).
type VMessTarget struct {
	Name      string
	Host      string
	Port      int
	UUID      string
	AlterID   int
	Cipher    string
	Network   string
	TLS       bool
	SNI       string
	HostHead  string
	Path      string
	AllowInsecure bool
	Raw       string
}

// ParseVMessURI decodes a vmess:// share link.
func ParseVMessURI(raw string) (*VMessTarget, error) {
	raw = firstURILine(raw)
	payload := strings.TrimSpace(strings.TrimPrefix(raw, "vmess://"))
	if i := strings.Index(payload, "#"); i >= 0 {
		payload = payload[:i]
	}
	b, err := decodeB64(payload)
	if err != nil {
		return nil, fmt.Errorf("VMess 链接无法解码")
	}
	var v struct {
		Ps   string `json:"ps"`
		Add  string `json:"add"`
		Port any    `json:"port"`
		ID   string `json:"id"`
		Aid  any    `json:"aid"`
		Scy  string `json:"scy"`
		Net  string `json:"net"`
		Host string `json:"host"`
		Path string `json:"path"`
		TLS  string `json:"tls"`
		SNI  string `json:"sni"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("VMess 链接无效")
	}
	port := anyToInt(v.Port)
	if v.Add == "" || port < 1 || v.ID == "" {
		return nil, fmt.Errorf("VMess 链接缺少主机、端口或 UUID")
	}
	netw, err := parseNetwork(v.Net)
	if err != nil {
		return nil, err
	}
	return &VMessTarget{
		Name:    strings.TrimSpace(v.Ps),
		Host:    v.Add,
		Port:    port,
		UUID:    v.ID,
		AlterID: anyToInt(v.Aid),
		Cipher:  nz(v.Scy, "auto"),
		Network: netw,
		TLS:     strings.EqualFold(v.TLS, "tls"),
		SNI:     v.SNI,
		HostHead: v.Host,
		Path:    v.Path,
		Raw:     raw,
	}, nil
}

func anyToInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(n))
		return i
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

// VMessClashYAML renders one Clash proxy entry for a VMess target.
func VMessClashYAML(t *VMessTarget, name string) (string, error) {
	if t == nil || t.Host == "" || t.Port < 1 || t.UUID == "" {
		return "", fmt.Errorf("VMess 链接缺少主机、端口或 UUID")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  - name: %s\n    server: %s\n    port: %d\n", yq(name), yq(t.Host), t.Port)
	b.WriteString("    type: vmess\n")
	fmt.Fprintf(&b, "    uuid: %s\n", yq(t.UUID))
	fmt.Fprintf(&b, "    alterId: %d\n", t.AlterID)
	fmt.Fprintf(&b, "    cipher: %s\n", yq(nz(t.Cipher, "auto")))
	b.WriteString("    udp: true\n")
	netw := t.Network
	if netw == "" {
		netw = "tcp"
	}
	fmt.Fprintf(&b, "    network: %s\n", yq(netw))
	if t.TLS {
		b.WriteString("    tls: true\n")
		sni := t.SNI
		if sni == "" {
			sni = t.Host
		}
		fmt.Fprintf(&b, "    servername: %s\n", yq(sni))
	}
	st := &ShareTarget{Network: netw, Path: t.Path, HostHeader: t.HostHead}
	writeShareClashTransport(&b, st)
	return b.String(), nil
}

// VMessSingboxOutbound renders one sing-box outbound for a VMess target.
func VMessSingboxOutbound(tag string, t *VMessTarget) (map[string]any, error) {
	if t == nil || t.Host == "" || t.Port < 1 || t.UUID == "" {
		return nil, fmt.Errorf("VMess 链接缺少主机、端口或 UUID")
	}
	ob := map[string]any{
		"type":        "vmess",
		"tag":         tag,
		"server":      t.Host,
		"server_port": t.Port,
		"uuid":        t.UUID,
		"security":    nz(t.Cipher, "auto"),
		"alter_id":    t.AlterID,
	}
	if t.TLS {
		tls := map[string]any{"enabled": true}
		if sni := tlsServerName(t.SNI, t.Host); sni != "" {
			tls["server_name"] = sni
		}
		ob["tls"] = tls
	}
	st := &ShareTarget{Network: t.Network, Path: t.Path, HostHeader: t.HostHead}
	if tr := singShareTransport(st); tr != nil {
		ob["transport"] = tr
	}
	return ob, nil
}
