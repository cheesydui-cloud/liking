package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"liking/internal/db"
)

// Handler-level coverage for the portal /api/me/* routes (report item
// 19): the portal is the surface ordinary users touch, and it previously
// had only the nodes/starred test. These tests pin the auth boundary
// (no session -> 401, disabled account -> 403) and the data boundary
// (every /me response contains only the caller's own data).

type meFixture struct {
	ts      *httptest.Server
	db      *sql.DB
	admin   *http.Client
	alice   *http.Client
	bob     *http.Client
	carol   *http.Client
	aliceID int64
	bobID   int64
	inbound int64
}

func meLoginClient(t *testing.T, base, username, password string) *http.Client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	body, _ := json.Marshal(map[string]string{"username": username, "password": password})
	res, err := c.Post(base+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	decodeRes(t, res, nil)
	return c
}

func newMeFixture(t *testing.T) *meFixture {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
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
	mkUser("carol", "carol12", "user")

	srv, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	f := &meFixture{ts: ts, db: d, aliceID: alice.ID, bobID: bob.ID}
	f.admin = meLoginClient(t, ts.URL, "admin", "secret12")

	// One server + one inbound, created by admin through the API.
	body, _ := json.Marshal(map[string]string{"name": "n1", "public_host": "10.0.0.1"})
	res, err := f.admin.Post(ts.URL+"/api/servers", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var created struct {
		Server struct {
			ID int64 `json:"id"`
		} `json:"server"`
	}
	decodeRes(t, res, &created)

	inBody, _ := json.Marshal(map[string]any{
		"server_id": created.Server.ID, "name": "node-a",
		"profile": "vless-reality-vision", "port": 8443,
	})
	res, err = f.admin.Post(ts.URL+"/api/inbounds", "application/json", bytes.NewReader(inBody))
	if err != nil {
		t.Fatal(err)
	}
	var inOut struct {
		Inbound struct {
			ID int64 `json:"id"`
		} `json:"inbound"`
	}
	decodeRes(t, res, &inOut)
	f.inbound = inOut.Inbound.ID

	// Package covering the server, bound to alice and bob only; carol
	// has no package and must see no nodes.
	pkgBody, _ := json.Marshal(map[string]any{
		"name": "std", "traffic_bytes": 0, "cycle_days": 30, "direction": "oneway",
		"server_ids": []int64{created.Server.ID},
	})
	res, err = f.admin.Post(ts.URL+"/api/packages", "application/json", bytes.NewReader(pkgBody))
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Package struct {
			ID int64 `json:"id"`
		} `json:"package"`
	}
	decodeRes(t, res, &pkg)
	for _, uid := range []int64{alice.ID, bob.ID} {
		bind, _ := json.Marshal(map[string]any{"package_id": pkg.Package.ID})
		res = doJSON(t, f.admin, http.MethodPut, ts.URL+"/api/users/"+itoa(uid), bind)
		decodeRes(t, res, nil)
	}

	// Same inbound, same day, very different per-user traffic.
	today := db.ClockDay(d)
	if err := db.AddDailyTraffic(d, today, alice.ID, f.inbound, 100, 200); err != nil {
		t.Fatal(err)
	}
	if err := db.AddDailyTraffic(d, today, bob.ID, f.inbound, 9000, 8000); err != nil {
		t.Fatal(err)
	}

	f.alice = meLoginClient(t, ts.URL, "alice", "alice12")
	f.bob = meLoginClient(t, ts.URL, "bob", "bob12345")
	f.carol = meLoginClient(t, ts.URL, "carol", "carol12")
	return f
}

func getRaw(t *testing.T, c *http.Client, url string) (int, []byte) {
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
	return res.StatusCode, b
}

func TestMeEndpointsRequireLogin(t *testing.T) {
	f := newMeFixture(t)
	anon := &http.Client{}
	for _, path := range []string{"/api/me", "/api/me/traffic", "/api/me/nodes", "/api/me/forwards", "/api/me/telegram"} {
		code, _ := getRaw(t, anon, f.ts.URL+path)
		if code != http.StatusUnauthorized {
			t.Fatalf("GET %s without session: %d, want 401", path, code)
		}
	}
	res, err := anon.Post(f.ts.URL+"/api/me/rotate-sub", "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST /api/me/rotate-sub without session: %d, want 401", res.StatusCode)
	}
	// A forged session cookie is rejected the same way.
	forged := &http.Client{}
	req, _ := http.NewRequest("GET", f.ts.URL+"/api/me", nil)
	req.AddCookie(&http.Cookie{Name: "liking_session", Value: "not-a-real-token"})
	res2, err := forged.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	if res2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("forged cookie: %d, want 401", res2.StatusCode)
	}
}

type mePayload struct {
	User struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
		Role     string `json:"role"`
		SubToken string `json:"sub_token"`
	} `json:"user"`
}

func getMe(t *testing.T, c *http.Client, base string) mePayload {
	t.Helper()
	res, err := c.Get(base + "/api/me")
	if err != nil {
		t.Fatal(err)
	}
	var me mePayload
	decodeRes(t, res, &me)
	return me
}

func TestMeReturnsOnlyOwnIdentity(t *testing.T) {
	f := newMeFixture(t)
	meA := getMe(t, f.alice, f.ts.URL)
	if meA.User.ID != f.aliceID || meA.User.Username != "alice" || meA.User.Role != "user" {
		t.Fatalf("alice /me: %+v", meA.User)
	}
	if meA.User.SubToken == "" {
		t.Fatal("alice /me: empty sub_token")
	}
	meB := getMe(t, f.bob, f.ts.URL)
	if meB.User.ID != f.bobID || meB.User.Username != "bob" {
		t.Fatalf("bob /me: %+v", meB.User)
	}
	if meA.User.SubToken == meB.User.SubToken {
		t.Fatal("sub tokens must differ per user")
	}
	// Raw body must not leak the other user's identity or token.
	_, raw := getRaw(t, f.alice, f.ts.URL+"/api/me")
	if strings.Contains(string(raw), `"bob"`) || strings.Contains(string(raw), meB.User.SubToken) {
		t.Fatalf("alice /me leaks bob data: %s", raw)
	}
}

func TestMeTrafficOnlyOwnRows(t *testing.T) {
	f := newMeFixture(t)
	type trafficResp struct {
		Days []struct {
			Day  string `json:"day"`
			Up   int64  `json:"up"`
			Down int64  `json:"down"`
		} `json:"days"`
		Inbounds []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
			Up   int64  `json:"up"`
			Down int64  `json:"down"`
		} `json:"inbounds"`
	}
	get := func(c *http.Client) trafficResp {
		t.Helper()
		res, err := c.Get(f.ts.URL + "/api/me/traffic?days=1")
		if err != nil {
			t.Fatal(err)
		}
		var out trafficResp
		decodeRes(t, res, &out)
		return out
	}
	sum := func(tr trafficResp) (int64, int64) {
		var up, down int64
		for _, d := range tr.Days {
			up += d.Up
			down += d.Down
		}
		return up, down
	}
	a := get(f.alice)
	if up, down := sum(a); up != 100 || down != 200 {
		t.Fatalf("alice traffic days sum %d/%d, want 100/200", up, down)
	}
	if len(a.Inbounds) != 1 || a.Inbounds[0].Up != 100 || a.Inbounds[0].Down != 200 {
		t.Fatalf("alice traffic inbounds %+v", a.Inbounds)
	}
	b := get(f.bob)
	if up, down := sum(b); up != 9000 || down != 8000 {
		t.Fatalf("bob traffic days sum %d/%d, want 9000/8000", up, down)
	}
	if len(b.Inbounds) != 1 || b.Inbounds[0].Up != 9000 || b.Inbounds[0].Down != 8000 {
		t.Fatalf("bob traffic inbounds %+v", b.Inbounds)
	}
	// Carol has no traffic at all.
	cc := get(f.carol)
	if up, down := sum(cc); up != 0 || down != 0 {
		t.Fatalf("carol traffic %d/%d, want 0/0", up, down)
	}
	if len(cc.Inbounds) != 0 {
		t.Fatalf("carol inbounds %+v", cc.Inbounds)
	}
}

func TestMeNodesScopedToOwnPackageAndStars(t *testing.T) {
	f := newMeFixture(t)
	type nodesResp struct {
		Nodes []struct {
			ID  int64  `json:"id"`
			URI string `json:"uri"`
		} `json:"nodes"`
		Starred []int64 `json:"starred"`
	}
	get := func(c *http.Client) nodesResp {
		t.Helper()
		res, err := c.Get(f.ts.URL + "/api/me/nodes")
		if err != nil {
			t.Fatal(err)
		}
		var out nodesResp
		decodeRes(t, res, &out)
		return out
	}
	a := get(f.alice)
	if len(a.Nodes) != 1 || a.Nodes[0].ID != f.inbound || a.Nodes[0].URI == "" {
		t.Fatalf("alice nodes %+v", a.Nodes)
	}
	b := get(f.bob)
	if len(b.Nodes) != 1 || b.Nodes[0].ID != f.inbound {
		t.Fatalf("bob nodes %+v", b.Nodes)
	}
	// Same node, different people: the subscription URI embeds each
	// user's own client credentials, so the URIs must differ.
	if a.Nodes[0].URI == b.Nodes[0].URI {
		t.Fatal("alice and bob received identical node URIs")
	}
	// Carol has no package: no nodes.
	if cc := get(f.carol); len(cc.Nodes) != 0 {
		t.Fatalf("carol nodes %+v, want none", cc.Nodes)
	}
	// Starred is an admin-only feature by design (handleMeStarred
	// rejects non-admins, handleMeNodes only loads stars for admins):
	// alice cannot set it, and the admin's stars never leak into a
	// normal user's response.
	star, _ := json.Marshal(map[string]any{"inbound_ids": []int64{f.inbound}})
	res := doJSON(t, f.alice, http.MethodPut, f.ts.URL+"/api/me/starred", star)
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("alice PUT /api/me/starred: %d, want 403", res.StatusCode)
	}
	res = doJSON(t, f.admin, http.MethodPut, f.ts.URL+"/api/me/starred", star)
	decodeRes(t, res, nil)
	adminNodes := get(f.admin)
	if len(adminNodes.Starred) != 1 || adminNodes.Starred[0] != f.inbound {
		t.Fatalf("admin starred %+v", adminNodes.Starred)
	}
	if got := get(f.alice); len(got.Starred) != 0 {
		t.Fatalf("alice starred %+v, want none", got.Starred)
	}
	if got := get(f.bob); len(got.Starred) != 0 {
		t.Fatalf("bob starred %+v, want none", got.Starred)
	}
}

func TestMeRotateSubOnlyRotatesOwnToken(t *testing.T) {
	f := newMeFixture(t)
	beforeA := getMe(t, f.alice, f.ts.URL).User.SubToken
	beforeB := getMe(t, f.bob, f.ts.URL).User.SubToken
	res, err := f.alice.Post(f.ts.URL+"/api/me/rotate-sub", "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	decodeRes(t, res, nil)
	afterA := getMe(t, f.alice, f.ts.URL).User.SubToken
	if afterA == "" || afterA == beforeA {
		t.Fatal("alice sub token did not rotate")
	}
	if got := getMe(t, f.bob, f.ts.URL).User.SubToken; got != beforeB {
		t.Fatal("bob sub token changed by alice's rotate")
	}
}

func TestMeDisabledUserRejected(t *testing.T) {
	f := newMeFixture(t)
	// Bob's session is already live; disabling the account must cut
	// off /me access on the very next request.
	if _, err := f.db.Exec(`UPDATE users SET enabled = 0 WHERE id = ?`, f.bobID); err != nil {
		t.Fatal(err)
	}
	code, _ := getRaw(t, f.bob, f.ts.URL+"/api/me")
	if code != http.StatusForbidden {
		t.Fatalf("disabled bob /api/me: %d, want 403", code)
	}
	code, _ = getRaw(t, f.bob, f.ts.URL+"/api/me/traffic")
	if code != http.StatusForbidden {
		t.Fatalf("disabled bob /api/me/traffic: %d, want 403", code)
	}
	// Alice is unaffected.
	if code, _ := getRaw(t, f.alice, f.ts.URL+"/api/me"); code != http.StatusOK {
		t.Fatalf("alice /api/me after bob disabled: %d, want 200", code)
	}
}
