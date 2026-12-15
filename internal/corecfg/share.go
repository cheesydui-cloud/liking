package corecfg

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"liking/internal/db"
)

func ShareHost(in *db.Inbound) string {
	if in == nil {
		return ""
	}
	if h := strings.TrimSpace(in.ServerHost); h != "" {
		return h
	}
	return strings.TrimSpace(in.ConnectIP)
}

func ShareURI(in *db.Inbound, c *db.Client) (string, error) {
	if in == nil || c == nil {
		return "", fmt.Errorf("missing inbound/client")
	}
	host := ShareHost(in)
	if host == "" {
		// A WireGuard user with their own front address can still get a
		// link when the instance has no public address of its own.
		if in.Profile != ProfileWireGuard {
			return "", fmt.Errorf("服务器未填写公开地址")
		}
		if eh, _ := WGEndpoint(in, c); eh == "" {
			return "", fmt.Errorf("服务器未填写公开地址")
		}
	}
	st := ParseSettings(in.Settings)
	name := url.QueryEscape(in.Name)
	hp := hostPort(host, in.Port)

	switch in.Profile {
	case ProfileVLESSReality, ProfileVLESSRealityVision:
		q := url.Values{}
		q.Set("encryption", "none")
		q.Set("security", "reality")
		q.Set("type", "tcp")
		q.Set("sni", first(st.Strings("server_names")))
		q.Set("fp", nz(st.String("fingerprint"), DefaultFingerprint))
		q.Set("pbk", st.String("public_key"))
		q.Set("sid", first(st.Strings("short_ids")))
		if spx := st.String("spider_x"); spx != "" {
			q.Set("spx", spx)
		}
		if Vision(in.Profile) {
			q.Set("flow", "xtls-rprx-vision")
		}
		return fmt.Sprintf("vless://%s@%s?%s#%s", c.UUID, hp, q.Encode(), name), nil
	case ProfileVLESSXHTTP:
		q := url.Values{}
		q.Set("encryption", "none")
		q.Set("security", "tls")
		q.Set("type", "xhttp")
		q.Set("path", st.String("path"))
		q.Set("mode", nz(st.String("mode"), "auto"))
		sni := st.String("sni")
		if sni == "" {
			sni = host
		}
		q.Set("sni", sni)
		q.Set("fp", nz(st.String("fingerprint"), DefaultFingerprint))
		q.Set("alpn", strings.Join(st.ALPN(), ","))
		if h := st.String("host"); h != "" {
			q.Set("host", h)
		}
		return fmt.Sprintf("vless://%s@%s?%s#%s", c.UUID, hp, q.Encode(), name), nil
	case ProfileVLESSXHTTPReality:
		q := url.Values{}
		q.Set("encryption", "none")
		q.Set("security", "reality")
		q.Set("type", "xhttp")
		q.Set("path", st.String("path"))
		q.Set("mode", nz(st.String("mode"), "auto"))
		q.Set("sni", first(st.Strings("server_names")))
		q.Set("fp", nz(st.String("fingerprint"), DefaultFingerprint))
		q.Set("pbk", st.String("public_key"))
		q.Set("sid", first(st.Strings("short_ids")))
		if spx := st.String("spider_x"); spx != "" {
			q.Set("spx", spx)
		}
		if h := st.String("host"); h != "" {
			q.Set("host", h)
		}
		return fmt.Sprintf("vless://%s@%s?%s#%s", c.UUID, hp, q.Encode(), name), nil
	case ProfileTrojanTLS:
		q := url.Values{}
		q.Set("security", "tls")
		q.Set("type", "tcp")
		sni := st.String("sni")
		if sni == "" {
			sni = host
		}
		q.Set("sni", sni)
		q.Set("fp", nz(st.String("fingerprint"), DefaultFingerprint))
		q.Set("alpn", strings.Join(st.ALPN(), ","))
		return fmt.Sprintf("trojan://%s@%s?%s#%s", url.QueryEscape(c.Password), hp, q.Encode(), name), nil
	case ProfileSS2022:
		method := st.String("method")
		combined := st.String("server_password") + ":" + c.Password
		userinfo := base64.RawURLEncoding.EncodeToString([]byte(method + ":" + combined))
		return fmt.Sprintf("ss://%s@%s#%s", userinfo, hp, name), nil
	case ProfileAnyTLS:
		q := url.Values{}
		sni := st.String("sni")
		if sni == "" {
			sni = host
		}
		q.Set("sni", sni)
		q.Set("fp", nz(st.String("fingerprint"), DefaultFingerprint))
		q.Set("alpn", strings.Join(st.ALPN(), ","))
		return fmt.Sprintf("anytls://%s@%s?%s#%s", url.QueryEscape(c.Password), hp, q.Encode(), name), nil
	case ProfileHysteria2:
		q := url.Values{}
		sni := tlsServerName(st.String("sni"), host)
		if sni != "" {
			q.Set("sni", sni)
		}
		q.Set("alpn", "h3")
		q.Set("insecure", "0")
		if st.Bool("obfs", true) {
			q.Set("obfs", "salamander")
			q.Set("obfs-password", st.String("obfs_password"))
		}
		if up := st.Int("up_mbps", 0); up > 0 {
			q.Set("upmbps", strconv.Itoa(up))
			q.Set("downmbps", strconv.Itoa(st.Int("down_mbps", 0)))
		}
		return fmt.Sprintf("hysteria2://%s@%s?%s#%s", url.PathEscape(c.Password), hp, q.Encode(), name), nil
	case ProfilePortForward:
		return "", fmt.Errorf("端口中转没有分享链接")
	case ProfileTailscale:
		// Tailscale has no share-URI form in any subscription format;
		// users connect from the portal's Tailscale card instead.
		return "", fmt.Errorf("Tailscale 节点不生成分享链接，请在门户的 Tailscale 卡片里连接")
	case ProfileSOCKS5:
		user := clientSocksUser(c)
		if user == "" || strings.TrimSpace(c.Password) == "" {
			return "", fmt.Errorf("SOCKS5 缺少用户名或密码")
		}
		uri := FormatSocksURI(&SocksTarget{Host: host, Port: in.Port, User: user, Pass: c.Password})
		return uri + "#" + name, nil
	case ProfileWireGuard:
		return wireGuardShareURI(in, c)
	case ProfileMieru:
		// Shadowrocket: mierus://user:pass@host?udp=1&port=39198&profile=default
		user := c.Username
		if user == "" {
			user = c.Email
		}
		udp := "0"
		tr := strings.ToUpper(st.String("transport"))
		if tr == "UDP" || tr == "BOTH" {
			udp = "1"
		}
		userinfo := url.UserPassword(user, c.Password).String()
		return fmt.Sprintf("mierus://%s@%s?udp=%s&port=%s&profile=default#%s", userinfo, shareHostOnly(host), udp, strconv.Itoa(in.Port), name), nil
	default:
		return "", fmt.Errorf("未知协议")
	}
}

func nz(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func shareHostOnly(host string) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "[" + host + "]"
	}
	return host
}
