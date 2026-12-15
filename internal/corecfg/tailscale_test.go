package corecfg

import (
	"strings"
	"testing"

	"liking/internal/db"
)

func TestNormalizeTailscale(t *testing.T) {
	bad := &db.Inbound{Profile: ProfileTailscale, Name: "TS 出口", Port: 41641,
		Settings: `{"hostname":"My_Exit!"}`}
	if err := Normalize(bad, nil); err == nil {
		t.Fatal("invalid hostname must be rejected")
	}
	chain := &db.Inbound{Profile: ProfileTailscale, Name: "x", Port: 41641, LineKind: "chain",
		Settings: `{}`}
	if err := Normalize(chain, nil); err == nil {
		t.Fatal("chain line kind must be rejected for Tailscale")
	}
	in := &db.Inbound{Profile: ProfileTailscale, Name: "TS 出口", Port: 41641,
		RejectCN: true, Settings: `{"hostname":"Exit-A"}`}
	if err := Normalize(in, nil); err != nil {
		t.Fatal(err)
	}
	st := ParseSettings(in.Settings)
	if st.String("hostname") != "exit-a" {
		t.Fatalf("hostname not normalized: %q", st.String("hostname"))
	}
	if in.RejectCN {
		t.Fatal("RejectCN must be forced off")
	}
	if in.LineKind != "direct" {
		t.Fatalf("line kind = %q", in.LineKind)
	}
	// No explicit hostname: TSHostnameFor derives one from the name.
	plain := &db.Inbound{ID: 9, Profile: ProfileTailscale, Name: "日本 出口", Port: 41641, Settings: `{}`}
	if err := Normalize(plain, nil); err != nil {
		t.Fatal(err)
	}
	if hn := TSHostnameFor(plain); hn == "" || strings.Contains(hn, " ") || hn != strings.ToLower(hn) {
		t.Fatalf("derived hostname %q", hn)
	}
}

func TestTailscaleConflictAndSpec(t *testing.T) {
	a := &db.Inbound{ID: 1, Profile: ProfileTailscale}
	b := &db.Inbound{ID: 2, Profile: ProfileTailscale}
	if err := TailscaleConflict(a, []*db.Inbound{b}); err == nil {
		t.Fatal("second TS node on the same instance must conflict")
	}
	if err := TailscaleConflict(a, []*db.Inbound{a}); err != nil {
		t.Fatalf("self must not conflict: %v", err)
	}
	proto, network, _ := Spec(ProfileTailscale)
	if proto != "tailscale" || network != "udp" {
		t.Fatalf("spec %q %q", proto, network)
	}
	if CoreFor(ProfileTailscale) != CoreTailscale {
		t.Fatalf("core %q", CoreFor(ProfileTailscale))
	}
	if _, err := ShareURI(a, &db.Client{}); err == nil {
		t.Fatal("ShareURI must refuse Tailscale")
	}
}

func TestBuildTailscaleGating(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	in := &db.Inbound{ID: 5, Profile: ProfileTailscale, Name: "exit", Port: 41641,
		Enabled: true, Settings: `{"hostname":"exit-a"}`}
	// Unconfigured control plane: empty config, no exits.
	cfg, err := buildTailscale(d, []*db.Inbound{in})
	if err != nil {
		t.Fatal(err)
	}
	if cfg == nil || len(cfg.Exits) != 0 {
		t.Fatalf("unconfigured must produce no exits, got %+v", cfg)
	}
	// URL without the exit key: still nothing to join with.
	if err := db.SetSetting(d, SettingHeadscaleURL, "https://hs.example.com"); err != nil {
		t.Fatal(err)
	}
	cfg, err = buildTailscale(d, []*db.Inbound{in})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Exits) != 0 {
		t.Fatalf("keyless must produce no exits, got %+v", cfg)
	}
	if err := db.SetSetting(d, SettingTSExitAuthKey, "tskey-auth-x"); err != nil {
		t.Fatal(err)
	}
	cfg, err = buildTailscale(d, []*db.Inbound{in})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Exits) != 1 {
		t.Fatalf("configured: %+v", cfg)
	}
	ex := cfg.Exits[0]
	if ex.LoginServer != "https://hs.example.com" || ex.AuthKey != "tskey-auth-x" ||
		ex.Hostname != "exit-a" || ex.Port != 41641 || ex.InboundID != 5 {
		t.Fatalf("exit %+v", ex)
	}
	// Disabled inbound is skipped.
	in.Enabled = false
	cfg, err = buildTailscale(d, []*db.Inbound{in})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Exits) != 0 {
		t.Fatalf("disabled inbound must be skipped, got %+v", cfg)
	}
}
