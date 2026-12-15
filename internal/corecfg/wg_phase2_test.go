package corecfg

import (
	"strings"
	"testing"

	"liking/internal/db"
)

// Phase 2 (v0.14.0): per-user endpoint override + package guide header.

func wgPhase2Fixture(t *testing.T) (*db.Inbound, *db.Client) {
	t.Helper()
	in := &db.Inbound{
		Name: "us", Profile: ProfileWireGuard, Port: 51820, LineKind: "direct",
		ServerHost: "cm.example", Settings: "{}",
	}
	if err := Normalize(in, nil); err != nil {
		t.Fatal(err)
	}
	c, err := NewWireGuardClient(&db.User{ID: 1}, in, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Enabled = true
	return in, c
}

func TestWGEndpointOverride(t *testing.T) {
	in, c := wgPhase2Fixture(t)

	// No override: default endpoint, byte-identical to the old behavior.
	h, p := WGEndpoint(in, c)
	if h != "cm.example" || p != 51820 {
		t.Fatalf("default endpoint %s:%d", h, p)
	}
	conf, err := WireGuardClientConf(in, c, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(conf, "Endpoint = cm.example:51820\n") || strings.HasPrefix(conf, "#") {
		t.Fatalf("default conf\n%s", conf)
	}

	// Host-only override keeps the node port in all four formats.
	c.WGDialHost = "front.example.com"
	h, p = WGEndpoint(in, c)
	if h != "front.example.com" || p != 51820 {
		t.Fatalf("host-only endpoint %s:%d", h, p)
	}
	conf, err = WireGuardClientConf(in, c, "")
	if err != nil || !strings.Contains(conf, "Endpoint = front.example.com:51820\n") {
		t.Fatalf("host-only conf\n%s %v", conf, err)
	}
	uri, err := ShareURI(in, c)
	if err != nil || !strings.Contains(uri, "@front.example.com:51820?") {
		t.Fatalf("host-only uri %s %v", uri, err)
	}
	_, yaml, err := ClashProxyYAML(in, c)
	if err != nil || !strings.Contains(yaml, "server: \"front.example.com\"") || !strings.Contains(yaml, "port: 51820") {
		t.Fatalf("host-only clash %v\n%s", err, yaml)
	}
	ob, err := SingboxOutbound(in, c)
	if err != nil {
		t.Fatal(err)
	}
	peer := SingboxEndpoint(ob)["peers"].([]any)[0].(map[string]any)
	if peer["address"] != "front.example.com" || peer["port"] != 51820 {
		t.Fatalf("host-only singbox peer %+v", peer)
	}

	// Host:port override wins wholesale in all four formats.
	c.WGDialHost = "front.example.com:443"
	h, p = WGEndpoint(in, c)
	if h != "front.example.com" || p != 443 {
		t.Fatalf("host:port endpoint %s:%d", h, p)
	}
	conf, _ = WireGuardClientConf(in, c, "")
	if !strings.Contains(conf, "Endpoint = front.example.com:443\n") {
		t.Fatalf("host:port conf\n%s", conf)
	}
	uri, _ = ShareURI(in, c)
	if !strings.Contains(uri, "@front.example.com:443?") {
		t.Fatalf("host:port uri %s", uri)
	}
	_, yaml, _ = ClashProxyYAML(in, c)
	if !strings.Contains(yaml, "port: 443") {
		t.Fatalf("host:port clash\n%s", yaml)
	}
	ob, _ = SingboxOutbound(in, c)
	peer = SingboxEndpoint(ob)["peers"].([]any)[0].(map[string]any)
	if peer["address"] != "front.example.com" || peer["port"] != 443 {
		t.Fatalf("host:port singbox peer %+v", peer)
	}

	// IP override, and clearing restores the default exactly.
	c.WGDialHost = "198.51.100.7:8443"
	conf, _ = WireGuardClientConf(in, c, "")
	if !strings.Contains(conf, "Endpoint = 198.51.100.7:8443\n") {
		t.Fatalf("ip conf\n%s", conf)
	}
	c.WGDialHost = ""
	conf, _ = WireGuardClientConf(in, c, "")
	if !strings.Contains(conf, "Endpoint = cm.example:51820\n") {
		t.Fatalf("cleared conf\n%s", conf)
	}

	// A dial host alone (no instance public address) still generates.
	in2 := *in
	in2.ServerHost = ""
	in2.ConnectIP = ""
	c.WGDialHost = "only-front.example.com"
	conf, err = WireGuardClientConf(&in2, c, "")
	if err != nil || !strings.Contains(conf, "Endpoint = only-front.example.com:51820\n") {
		t.Fatalf("dial-only conf\n%s %v", conf, err)
	}
	if _, err := ShareURI(&in2, c); err != nil {
		t.Fatalf("dial-only uri %v", err)
	}
	if _, _, err := ClashProxyYAML(&in2, c); err != nil {
		t.Fatalf("dial-only clash %v", err)
	}
	if _, err := SingboxOutbound(&in2, c); err != nil {
		t.Fatalf("dial-only singbox %v", err)
	}
	// And without either address it still refuses.
	c.WGDialHost = ""
	if _, err := WireGuardClientConf(&in2, c, ""); err == nil {
		t.Fatal("no address at all must error")
	}
}

func TestValidWGDialHost(t *testing.T) {
	for _, ok := range []string{"", "front.example.com", "front.example.com:443", "198.51.100.7", "198.51.100.7:8443", "[2001:db8::1]:51820", "2001:db8::1", "a-b-c.example"} {
		if err := ValidWGDialHost(ok); err != nil {
			t.Fatalf("want ok %q: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://x.example", "x.example/path", "x.example:0", "x.example:65536", "x.example:abc", "x.example:", "exa mple.com", "x..example.com", ":443", "x.example:1:2"} {
		if err := ValidWGDialHost(bad); err == nil {
			t.Fatalf("want error %q", bad)
		}
	}
}

func TestWGConfGuideHeader(t *testing.T) {
	in, c := wgPhase2Fixture(t)
	base, err := WireGuardClientConf(in, c, "")
	if err != nil {
		t.Fatal(err)
	}
	// Whitespace-only guide = no header, byte-identical.
	ws, err := WireGuardClientConf(in, c, "  \n \n")
	if err != nil || ws != base {
		t.Fatalf("whitespace guide changed output\n%q vs\n%q", ws, base)
	}
	guide := "第一行：下载 WireGuard 客户端\n第二行：导入本配置\n\n有问题先重启客户端"
	conf, err := WireGuardClientConf(in, c, guide)
	if err != nil {
		t.Fatal(err)
	}
	want := "# 第一行：下载 WireGuard 客户端\n# 第二行：导入本配置\n#\n# 有问题先重启客户端\n\n" + base
	if conf != want {
		t.Fatalf("guide conf\n got %q\nwant %q", conf, want)
	}
	// CRLF input normalizes to the same header.
	crlf, err := WireGuardClientConf(in, c, strings.ReplaceAll(guide, "\n", "\r\n"))
	if err != nil || crlf != want {
		t.Fatalf("crlf guide conf\n got %q\nwant %q", crlf, want)
	}
	// Round-trip: stripping "# "/"#" prefixes reproduces the guide exactly.
	var lines []string
	for _, l := range strings.Split(strings.TrimSuffix(conf, base), "\n") {
		if l == "" {
			continue
		}
		lines = append(lines, strings.TrimPrefix(strings.TrimPrefix(l, "# "), "#"))
	}
	if strings.Join(lines, "\n") != guide {
		t.Fatalf("round trip %q vs %q", strings.Join(lines, "\n"), guide)
	}
}
