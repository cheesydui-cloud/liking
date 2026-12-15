package server

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liking/internal/corecfg"
	"liking/internal/db"
)

// Phase 2 (v0.14.0) end-to-end coverage: the package guide's two delivery
// channels (portal + .conf header), the remark leak check, and the
// endpoint-override drill (user writes, subscription keeps it across
// refreshes, admin writes the same field, clearing restores the default).

type wg2Fixture struct {
	ts      *httptest.Server
	admin   *http.Client
	alice   *http.Client
	bob     *http.Client
	aliceID int64
	bobID   int64
	wgID    int64
	vlessID int64
	pkgID   int64
	aliceTk string
	bobTk   string
}

func itoaRaw(id int64) string {
	b, _ := json.Marshal(id)
	return string(b)
}

func wg2Get(t *testing.T, c *http.Client, url string) (int, string) {
	t.Helper()
	res, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(b)
}

func wg2Put(t *testing.T, c *http.Client, url string, payload any) (int, string) {
	t.Helper()
	body, _ := json.Marshal(payload)
	res := doJSON(t, c, http.MethodPut, url, body)
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(b)
}

func newWG2Fixture(t *testing.T) *wg2Fixture {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.SetSetting(d, settingWGDirectEnabled, "1"); err != nil {
		t.Fatal(err)
	}
	mkUser := func(name, pw, role string) *db.User {
		t.Helper()
		hash, err := HashPassword(pw)
		if err != nil {
			t.Fatal(err)
		}
		u, err := db.CreateUser(d, name, hash, role, "")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	mkUser("admin", "secret12", "admin")
	alice := mkUser("alice", "alice12", "user")
	bob := mkUser("bob", "bob12345", "user")

	srv, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	f := &wg2Fixture{ts: ts, aliceID: alice.ID, bobID: bob.ID}
	f.admin = meLoginClient(t, ts.URL, "admin", "secret12")

	post := func(path string, payload any, out any) {
		t.Helper()
		body, _ := json.Marshal(payload)
		res, err := f.admin.Post(ts.URL+path, "application/json", strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		decodeRes(t, res, out)
	}
	var srvOut struct {
		Server struct {
			ID int64 `json:"id"`
		} `json:"server"`
	}
	post("/api/servers", map[string]string{"name": "n1", "public_host": "wg.example.com"}, &srvOut)

	var wgOut struct {
		Inbound struct {
			ID int64 `json:"id"`
		} `json:"inbound"`
	}
	post("/api/inbounds", map[string]any{"server_id": srvOut.Server.ID, "name": "wg-us", "profile": "wireguard", "port": 51820}, &wgOut)
	f.wgID = wgOut.Inbound.ID
	var vlOut struct {
		Inbound struct {
			ID int64 `json:"id"`
		} `json:"inbound"`
	}
	post("/api/inbounds", map[string]any{"server_id": srvOut.Server.ID, "name": "vl-a", "profile": "vless-reality-vision", "port": 8443}, &vlOut)
	f.vlessID = vlOut.Inbound.ID

	var pkgOut struct {
		Package struct {
			ID int64 `json:"id"`
		} `json:"package"`
	}
	post("/api/packages", map[string]any{
		"name": "wgpack", "traffic_bytes": 0, "cycle_days": 30, "direction": "oneway",
		"inbound_ids": []int64{f.wgID, f.vlessID},
		"remark":      "LEAKCHECK-remark-7f3a",
	}, &pkgOut)
	f.pkgID = pkgOut.Package.ID

	for _, uid := range []int64{alice.ID, bob.ID} {
		code, body := wg2Put(t, f.admin, ts.URL+"/api/users/"+itoaRaw(uid), map[string]any{"package_id": f.pkgID})
		if code != 200 {
			t.Fatalf("bind package: %d %s", code, body)
		}
		u, err := db.GetUser(d, uid)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := corecfg.ProvisionUser(d, u); err != nil {
			t.Fatal(err)
		}
	}
	au, err := db.GetUser(d, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.aliceTk = au.SubToken
	bu, err := db.GetUser(d, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.bobTk = bu.SubToken
	f.alice = meLoginClient(t, ts.URL, "alice", "alice12")
	f.bob = meLoginClient(t, ts.URL, "bob", "bob12345")
	return f
}

func (f *wg2Fixture) sub(t *testing.T, token, format string) string {
	t.Helper()
	code, body := wg2Get(t, http.DefaultClient, f.ts.URL+"/api/sub/"+token+"/"+format)
	if code != 200 {
		t.Fatalf("sub %s: %d %s", format, code, body)
	}
	if format == "uri" {
		// The generic URI subscription is base64-wrapped.
		trimmed := strings.TrimSpace(body)
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if raw, err := enc.DecodeString(trimmed); err == nil && strings.Contains(string(raw), "://") {
				return string(raw)
			}
		}
	}
	return body
}

func wgLine(body, prefix string) string {
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, prefix) {
			return l
		}
	}
	return ""
}

func TestWGPhase2GuideAndEndpoint(t *testing.T) {
	f := newWG2Fixture(t)
	anon := http.DefaultClient
	_ = anon

	// --- Baseline: no guide, no override.
	_, nodesBody := wg2Get(t, f.alice, f.ts.URL+"/api/me/nodes")
	var nodes struct {
		Nodes []struct {
			ID         int64  `json:"id"`
			Profile    string `json:"profile"`
			Conf       string `json:"conf"`
			WGDialHost string `json:"wg_dial_host"`
		} `json:"nodes"`
		PackageGuide string `json:"package_guide"`
	}
	if err := json.Unmarshal([]byte(nodesBody), &nodes); err != nil {
		t.Fatal(err)
	}
	var baseConf string
	for _, n := range nodes.Nodes {
		if n.ID == f.wgID {
			baseConf = n.Conf
		}
	}
	if baseConf == "" || !strings.Contains(baseConf, "Endpoint = wg.example.com:51820\n") || strings.HasPrefix(baseConf, "#") {
		t.Fatalf("baseline conf\n%s", baseConf)
	}
	baseURI := f.sub(t, f.aliceTk, "uri")
	baseVLESS := wgLine(baseURI, "vless://")
	if baseVLESS == "" || !strings.Contains(wgLine(baseURI, "wireguard://"), "@wg.example.com:51820?") {
		t.Fatalf("baseline uri\n%s", baseURI)
	}
	if strings.Contains(baseURI, "LEAKCHECK") {
		t.Fatal("remark leaked into baseline subscription")
	}

	// --- Guide set: portal + .conf header, remark nowhere.
	guide := "GUIDE-LINE-1 先装官方客户端\n第二行：导入配置\n\nGUIDE-LINE-3 连不上先看这里"
	code, body := wg2Put(t, f.admin, f.ts.URL+"/api/packages/"+itoaRaw(f.pkgID), map[string]any{"user_guide": guide})
	if code != 200 {
		t.Fatalf("set guide: %d %s", code, body)
	}
	_, meBody := wg2Get(t, f.alice, f.ts.URL+"/api/me")
	var me struct {
		User struct {
			PackageGuide string `json:"package_guide"`
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(meBody), &me); err != nil {
		t.Fatal(err)
	}
	if me.User.PackageGuide != guide {
		t.Fatalf("portal guide %q", me.User.PackageGuide)
	}
	_, nodesBody = wg2Get(t, f.alice, f.ts.URL+"/api/me/nodes")
	if err := json.Unmarshal([]byte(nodesBody), &nodes); err != nil {
		t.Fatal(err)
	}
	if nodes.PackageGuide != guide {
		t.Fatalf("nodes payload guide %q", nodes.PackageGuide)
	}
	wantHeader := "# GUIDE-LINE-1 先装官方客户端\n# 第二行：导入配置\n#\n# GUIDE-LINE-3 连不上先看这里\n\n"
	for _, n := range nodes.Nodes {
		if n.ID == f.wgID {
			if n.Conf != wantHeader+baseConf {
				t.Fatalf("guide conf\n got %q\nwant %q", n.Conf, wantHeader+baseConf)
			}
		}
	}
	for _, surface := range []string{meBody, nodesBody, f.sub(t, f.aliceTk, "uri"), f.sub(t, f.aliceTk, "clash"), f.sub(t, f.aliceTk, "singbox")} {
		if strings.Contains(surface, "LEAKCHECK") {
			t.Fatalf("remark leaked into user surface:\n%s", surface)
		}
	}

	// --- Guide edit: existing user sees the new text on refresh.
	code, body = wg2Put(t, f.admin, f.ts.URL+"/api/packages/"+itoaRaw(f.pkgID), map[string]any{"user_guide": "GUIDE-V2 新版说明"})
	if code != 200 {
		t.Fatalf("edit guide: %d %s", code, body)
	}
	_, nodesBody = wg2Get(t, f.alice, f.ts.URL+"/api/me/nodes")
	if err := json.Unmarshal([]byte(nodesBody), &nodes); err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes.Nodes {
		if n.ID == f.wgID {
			if !strings.HasPrefix(n.Conf, "# GUIDE-V2 新版说明\n\n") || strings.Contains(n.Conf, "GUIDE-LINE-1") {
				t.Fatalf("edited guide conf\n%s", n.Conf)
			}
		}
	}

	// --- Guide cleared: conf returns to the baseline bytes exactly.
	code, body = wg2Put(t, f.admin, f.ts.URL+"/api/packages/"+itoaRaw(f.pkgID), map[string]any{"user_guide": ""})
	if code != 200 {
		t.Fatalf("clear guide: %d %s", code, body)
	}
	_, nodesBody = wg2Get(t, f.alice, f.ts.URL+"/api/me/nodes")
	if err := json.Unmarshal([]byte(nodesBody), &nodes); err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes.Nodes {
		if n.ID == f.wgID && n.Conf != baseConf {
			t.Fatalf("cleared guide conf differs\n got %q\nwant %q", n.Conf, baseConf)
		}
	}

	// --- Guide length cap: 2001 runes rejected, 2000 accepted.
	code, _ = wg2Put(t, f.admin, f.ts.URL+"/api/packages/"+itoaRaw(f.pkgID), map[string]any{"user_guide": strings.Repeat("说", 2001)})
	if code != 400 {
		t.Fatalf("2001-rune guide: %d", code)
	}
	code, body = wg2Put(t, f.admin, f.ts.URL+"/api/packages/"+itoaRaw(f.pkgID), map[string]any{"user_guide": strings.Repeat("说", 2000)})
	if code != 200 {
		t.Fatalf("2000-rune guide: %d %s", code, body)
	}
	code, _ = wg2Put(t, f.admin, f.ts.URL+"/api/packages/"+itoaRaw(f.pkgID), map[string]any{"user_guide": ""})
	if code != 200 {
		t.Fatalf("re-clear guide: %d", code)
	}

	// --- Endpoint drill: user writes, refresh keeps it, others untouched.
	code, body = wg2Put(t, f.alice, f.ts.URL+"/api/me/nodes/"+itoaRaw(f.wgID)+"/dial-host", map[string]any{"wg_dial_host": "front.alice.example:443"})
	if code != 200 {
		t.Fatalf("user set dial host: %d %s", code, body)
	}
	if !strings.Contains(body, "Endpoint = front.alice.example:443") {
		t.Fatalf("dial-host response conf\n%s", body)
	}
	for i := 0; i < 2; i++ { // twice: the refresh must not wash it away
		uri := f.sub(t, f.aliceTk, "uri")
		if !strings.Contains(wgLine(uri, "wireguard://"), "@front.alice.example:443?") {
			t.Fatalf("refresh %d uri\n%s", i, uri)
		}
		clash := f.sub(t, f.aliceTk, "clash")
		if !strings.Contains(clash, "front.alice.example") || !strings.Contains(clash, "port: 443") {
			t.Fatalf("refresh %d clash\n%s", i, clash)
		}
		sing := f.sub(t, f.aliceTk, "singbox")
		portOK := strings.Contains(sing, `"port": 443`) || strings.Contains(sing, `"port":443`)
		if !strings.Contains(sing, `"front.alice.example"`) || !portOK {
			t.Fatalf("refresh %d singbox\n%s", i, sing)
		}
	}
	bobURI := f.sub(t, f.bobTk, "uri")
	if !strings.Contains(wgLine(bobURI, "wireguard://"), "@wg.example.com:51820?") {
		t.Fatalf("bob affected\n%s", bobURI)
	}

	// --- Admin writes the same field; user sees the admin value.
	code, body = wg2Put(t, f.admin, f.ts.URL+"/api/users/"+itoaRaw(f.aliceID)+"/wg-dial-host", map[string]any{"inbound_id": f.wgID, "wg_dial_host": "admin-front.example"})
	if code != 200 {
		t.Fatalf("admin set dial host: %d %s", code, body)
	}
	uri := f.sub(t, f.aliceTk, "uri")
	if !strings.Contains(wgLine(uri, "wireguard://"), "@admin-front.example:51820?") {
		t.Fatalf("admin-set uri\n%s", uri)
	}
	_, userNodes := wg2Get(t, f.admin, f.ts.URL+"/api/users/"+itoaRaw(f.aliceID)+"/nodes")
	if !strings.Contains(userNodes, `"wg_dial_host":"admin-front.example"`) {
		t.Fatalf("admin nodes view dial host\n%s", userNodes)
	}

	// --- Clearing restores the default everywhere, byte-identical conf.
	code, body = wg2Put(t, f.alice, f.ts.URL+"/api/me/nodes/"+itoaRaw(f.wgID)+"/dial-host", map[string]any{"wg_dial_host": ""})
	if code != 200 {
		t.Fatalf("clear dial host: %d %s", code, body)
	}
	uri = f.sub(t, f.aliceTk, "uri")
	if uri != baseURI {
		t.Fatalf("cleared uri differs from baseline\n got %s\nwant %s", uri, baseURI)
	}

	// --- Validation and wrong-profile guards.
	for _, bad := range []string{"http://bad.example", "x.example:99999", "x.example:abc", "a b.example"} {
		code, _ = wg2Put(t, f.alice, f.ts.URL+"/api/me/nodes/"+itoaRaw(f.wgID)+"/dial-host", map[string]any{"wg_dial_host": bad})
		if code != 400 {
			t.Fatalf("bad dial host %q: %d", bad, code)
		}
	}
	code, _ = wg2Put(t, f.alice, f.ts.URL+"/api/me/nodes/"+itoaRaw(f.vlessID)+"/dial-host", map[string]any{"wg_dial_host": "front.example"})
	if code != 400 {
		t.Fatalf("dial host on vless node: %d", code)
	}
	// Bob cannot touch alice's row through the admin route (he is not admin).
	code, _ = wg2Put(t, f.bob, f.ts.URL+"/api/users/"+itoaRaw(f.aliceID)+"/wg-dial-host", map[string]any{"inbound_id": f.wgID, "wg_dial_host": "evil.example"})
	if code == 200 {
		t.Fatal("non-admin reached the admin dial-host route")
	}

	// --- Non-WG line never moved through all of the above.
	finalURI := f.sub(t, f.aliceTk, "uri")
	if wgLine(finalURI, "vless://") != baseVLESS {
		t.Fatalf("vless line changed\n got %s\nwant %s", wgLine(finalURI, "vless://"), baseVLESS)
	}
}
