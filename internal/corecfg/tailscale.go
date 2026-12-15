package corecfg

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"liking/internal/db"
	"liking/internal/wsproto"
)

// Tailscale (Headscale route, v0.15.0). A Tailscale inbound is one exit
// node: tailscaled on that instance joins the panel's self-hosted
// Headscale as an exit node. Like WireGuard it is an agent-managed
// external daemon, not part of any core config bundle, and it never
// appears in subscription output (collectSubItems skips it and
// ShareURI refuses it).

// TSDefaultPort is tailscaled's WireGuard listen port. It becomes the
// inbound's port so the usual per-server port-conflict check covers it
// (plan §2.3: UDP 41641 must not collide with a node port).
const TSDefaultPort = 41641

// Settings keys for the Headscale connection. They live in corecfg
// because Build needs them; the server package references the same
// constants for its settings handlers and sync loop.
const (
	SettingHeadscaleURL       = "headscale_url"
	SettingHeadscaleAPIKey    = "headscale_api_key"
	SettingTSExitAuthKey      = "ts_exit_authkey"
	SettingTSExitAuthKeyExp   = "ts_exit_authkey_exp"
	SettingTSExitsUserID      = "ts_exits_user_id"
	SettingTSPolicyBackup     = "ts_policy_backup"
	SettingTSPolicyHash       = "ts_policy_hash"
	SettingTSEnabled          = "tailscale_enabled"
	SettingTSDeviceLimit      = "ts_device_limit"
)

// TSExitsUserName is the Headscale user that owns every exit node.
// User devices never live under it, so ACL groups stay unambiguous.
const TSExitsUserName = "panel-exits"

// TSHeadscaleUserName is the Headscale user name for one panel user.
func TSHeadscaleUserName(userID int64) string {
	return fmt.Sprintf("u%d", userID)
}

var tsHostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// TSHostnameFor derives the tailnet hostname for an exit inbound: the
// admin-chosen settings hostname when set, else a slug of the node
// name, else a stable id-based fallback. The hostname is what users
// see in their app's exit-node list, so it must stay recognisable.
func TSHostnameFor(in *db.Inbound) string {
	if in == nil {
		return ""
	}
	if h := strings.TrimSpace(ParseSettings(in.Settings).String("hostname")); h != "" {
		return h
	}
	if slug := tsSlug(in.Name); slug != "" {
		return slug
	}
	return fmt.Sprintf("exit-%d", in.ID)
}

func tsSlug(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	lastDash := false
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 63 {
		s = strings.Trim(s[:63], "-")
	}
	return s
}

func normalizeTailscale(st Settings) error {
	h := strings.ToLower(strings.TrimSpace(st.String("hostname")))
	if h != "" {
		if !tsHostnameRe.MatchString(h) {
			return fmt.Errorf("Tailscale 主机名只能用小写字母、数字和连字符，1–63 位，首尾不能是连字符")
		}
		st["hostname"] = h
	} else {
		delete(st, "hostname")
	}
	return nil
}

// TailscaleConflict enforces one Tailscale node per instance: a single
// tailscaled can join exactly one tailnet, so a second exit on the
// same machine has nothing to run on (same shape as MieruConflict).
func TailscaleConflict(in *db.Inbound, siblings []*db.Inbound) error {
	if in == nil || in.Profile != ProfileTailscale {
		return nil
	}
	for _, other := range siblings {
		if other == nil || other.ID == in.ID || other.Profile != ProfileTailscale {
			continue
		}
		return fmt.Errorf("这台实例已经有一个 Tailscale 节点了（一台机器只能跑一个 tailscaled）")
	}
	return nil
}

// buildTailscale assembles the agent's Tailscale desired state for one
// server. An exit is included only when the Headscale connection is
// fully configured (URL + a live exit auth key, both provisioned by
// the server's sync loop); before that the node simply has nothing to
// join with and the panel marks it waiting instead of pushing a
// half-config the agent would fail on.
func buildTailscale(d *sql.DB, ins []*db.Inbound) (*wsproto.TailscaleConfig, error) {
	cfg := &wsproto.TailscaleConfig{Exits: []wsproto.TailscaleExit{}}
	login, _ := db.GetSetting(d, SettingHeadscaleURL)
	key, _ := db.GetSetting(d, SettingTSExitAuthKey)
	login = strings.TrimSpace(login)
	key = strings.TrimSpace(key)
	if login == "" || key == "" {
		return cfg, nil
	}
	for _, in := range ins {
		if in == nil || !in.Enabled || in.Profile != ProfileTailscale {
			continue
		}
		port := in.Port
		if port < 1 || port > 65535 {
			port = TSDefaultPort
		}
		cfg.Exits = append(cfg.Exits, wsproto.TailscaleExit{
			InboundID:   in.ID,
			Hostname:    TSHostnameFor(in),
			LoginServer: login,
			AuthKey:     key,
			Port:        port,
		})
	}
	return cfg, nil
}
