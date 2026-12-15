package server

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"liking/internal/db"
)

// selfuseFixture builds an admin with one online server and three
// platform nodes, plus a plain user for the permission checks.
type selfuseFixture struct {
	d       *sql.DB
	ts      *httptest.Server
	admin   *http.Client
	alice   *http.Client
	token   string
	serverA int64
	serverB int64
	idA     int64 // vless on serverA, port 8443
	idB     int64 // vless on serverA, port 8444
	idC     int64 // vless on serverB, port 8445
}

func setupSelfuse(t *testing.T) *selfuseFixture {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	hash, _ := HashPassword("secret12")
	if _, err := db.CreateUser(d, "admin", hash, "admin", ""); err != nil {
		t.Fatal(err)
	}
	aliceHash, _ := HashPassword("alice12")
	if _, err := db.CreateUser(d, "alice", aliceHash, "user", ""); err != nil {
		t.Fatal(err)
	}
	srv, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	login, _ := json.Marshal(map[string]string{"username": "admin", "password": "secret12"})
	res, err := admin.Post(ts.URL+"/api/login", "application/json", bytes.NewReader(login))
	if err != nil {
		t.Fatal(err)
	}
	decodeRes(t, res, nil)

	mkServer := func(name, host string) int64 {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"name": name, "public_host": host})
		res, err := admin.Post(ts.URL+"/api/servers", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var created struct {
			Server struct {
				ID int64 `json:"id"`
			} `json:"server"`
		}
		decodeRes(t, res, &created)
		if _, err := d.Exec(`UPDATE servers SET online=1 WHERE id=?`, created.Server.ID); err != nil {
			t.Fatal(err)
		}
		return created.Server.ID
	}
	mkIn := func(serverID int64, name string, port int) int64 {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"server_id": serverID, "name": name, "profile": "vless-reality-vision", "port": port,
		})
		res, err := admin.Post(ts.URL+"/api/inbounds", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Inbound struct {
				ID int64 `json:"id"`
			} `json:"inbound"`
		}
		decodeRes(t, res, &out)
		if out.Inbound.ID == 0 {
			t.Fatalf("inbound id 0 for %s", name)
		}
		return out.Inbound.ID
	}

	f := &selfuseFixture{d: d, ts: ts, admin: admin}
	f.serverA = mkServer("srv-a", "10.0.0.1")
	f.serverB = mkServer("srv-b", "10.0.0.2")
	f.idA = mkIn(f.serverA, "node-a", 8443)
	f.idB = mkIn(f.serverA, "node-b", 8444)
	f.idC = mkIn(f.serverB, "node-c", 8445)

	res, err = admin.Get(ts.URL + "/api/me")
	if err != nil {
		t.Fatal(err)
	}
	var me struct {
		User struct {
			SubToken string `json:"sub_token"`
		} `json:"user"`
	}
	decodeRes(t, res, &me)
	f.token = me.User.SubToken

	ajar, _ := cookiejar.New(nil)
	f.alice = &http.Client{Jar: ajar}
	alogin, _ := json.Marshal(map[string]string{"username": "alice", "password": "alice12"})
	res, err = f.alice.Post(ts.URL+"/api/login", "application/json", bytes.NewReader(alogin))
	if err != nil {
		t.Fatal(err)
	}
	decodeRes(t, res, nil)
	return f
}

func (f *selfuseFixture) subText(t *testing.T, format string) string {
	t.Helper()
	res, err := f.admin.Get(f.ts.URL + "/api/sub/" + f.token + "/" + format)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("sub %s: %d %s", format, res.StatusCode, raw)
	}
	if format == "uri" {
		decoded, err := base64.StdEncoding.DecodeString(string(raw))
		if err != nil {
			t.Fatalf("b64 %v", err)
		}
		return string(decoded)
	}
	return string(raw)
}

type selfusePayloadT struct {
	Mode   bool `json:"mode"`
	Counts struct {
		List  int `json:"list"`
		InSub int `json:"in_sub"`
		Local int `json:"local"`
		Kids  int `json:"kids"`
	} `json:"counts"`
	List []struct {
		Key       string `json:"key"`
		Kind      string `json:"kind"`
		Name      string `json:"name"`
		Available bool   `json:"available"`
		Reason    string `json:"reason"`
	} `json:"list"`
	Pool struct {
		Groups []struct {
			ServerName string `json:"server_name"`
			Nodes      []struct {
				ID        int64 `json:"id"`
				Available bool  `json:"available"`
				Reason    string `json:"reason"`
				InList    bool  `json:"in_list"`
			} `json:"nodes"`
		} `json:"groups"`
		Kids struct {
			Status struct {
				Configured bool `json:"configured"`
				OK         bool `json:"ok"`
				Count      int  `json:"count"`
			} `json:"status"`
			Nodes []struct {
				Key  string `json:"key"`
				Name string `json:"name"`
			} `json:"nodes"`
		} `json:"kids"`
	} `json:"pool"`
}

func (f *selfuseFixture) payload(t *testing.T) selfusePayloadT {
	t.Helper()
	res, err := f.admin.Get(f.ts.URL + "/api/me/selfuse")
	if err != nil {
		t.Fatal(err)
	}
	var p selfusePayloadT
	decodeRes(t, res, &p)
	return p
}

func (f *selfuseFixture) putList(t *testing.T, entries []string) selfusePayloadT {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"entries": entries})
	res := doJSON(t, f.admin, http.MethodPut, f.ts.URL+"/api/me/selfuse/list", body)
	var p selfusePayloadT
	decodeRes(t, res, &p)
	return p
}

// TestSelfuseMigrationReconcilesSubscription is the migration
// reconciliation drill: enabling list mode imports exactly the nodes
// the subscription had, and the generated subscription is unchanged.
func TestSelfuseMigrationReconcilesSubscription(t *testing.T) {
	f := setupSelfuse(t)

	before := f.subText(t, "uri")
	for _, port := range []string{"8443", "8444", "8445"} {
		if !strings.Contains(before, ":"+port) {
			t.Fatalf("baseline sub missing port %s: %s", port, before)
		}
	}

	res, err := f.admin.Post(f.ts.URL+"/api/me/selfuse/enable", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	var p selfusePayloadT
	decodeRes(t, res, &p)
	if !p.Mode {
		t.Fatal("mode not on after enable")
	}
	if p.Counts.List != 3 || p.Counts.InSub != 3 || p.Counts.Local != 3 {
		t.Fatalf("counts after enable %+v", p.Counts)
	}
	after := f.subText(t, "uri")
	if after != before {
		t.Fatalf("subscription changed across migration\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// Removing one entry removes exactly that node.
	p = f.putList(t, []string{itoa(f.idA), itoa(f.idC)})
	if p.Counts.List != 2 || p.Counts.InSub != 2 {
		t.Fatalf("counts after trim %+v", p.Counts)
	}
	sub := f.subText(t, "uri")
	if !strings.Contains(sub, ":8443") || strings.Contains(sub, ":8444") || !strings.Contains(sub, ":8445") {
		t.Fatalf("trimmed sub %s", sub)
	}

	// Empty list = empty subscription (the new semantics, no reversal).
	p = f.putList(t, []string{})
	if p.Counts.List != 0 || p.Counts.InSub != 0 {
		t.Fatalf("counts after clear %+v", p.Counts)
	}
	if sub := strings.TrimSpace(f.subText(t, "uri")); sub != "" {
		t.Fatalf("empty list must give empty sub, got %q", sub)
	}
}

// TestSelfuseOfflineServerPausesNode: a listed node whose server goes
// offline stays in the list with its reason and pauses out of the sub.
func TestSelfuseOfflineServerPausesNode(t *testing.T) {
	f := setupSelfuse(t)
	res, err := f.admin.Post(f.ts.URL+"/api/me/selfuse/enable", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	decodeRes(t, res, nil)

	if _, err := f.d.Exec(`UPDATE servers SET online=0 WHERE id=?`, f.serverB); err != nil {
		t.Fatal(err)
	}
	p := f.payload(t)
	if p.Counts.List != 3 || p.Counts.InSub != 2 {
		t.Fatalf("counts with srv-b offline %+v", p.Counts)
	}
	found := false
	for _, row := range p.List {
		if row.Name == "node-c" {
			found = true
			if row.Available || row.Reason != "实例离线" {
				t.Fatalf("node-c row %+v", row)
			}
		}
	}
	if !found {
		t.Fatal("node-c missing from list")
	}
	sub := f.subText(t, "uri")
	if strings.Contains(sub, ":8445") || !strings.Contains(sub, ":8443") {
		t.Fatalf("sub with srv-b offline %s", sub)
	}
	// The picker pool shows the same reason and does not offer it.
	for _, g := range p.Pool.Groups {
		for _, n := range g.Nodes {
			if n.ID == f.idC && (n.Available || n.Reason != "实例离线") {
				t.Fatalf("pool node-c %+v", n)
			}
		}
	}
	// Recovery is automatic.
	if _, err := f.d.Exec(`UPDATE servers SET online=1 WHERE id=?`, f.serverB); err != nil {
		t.Fatal(err)
	}
	p = f.payload(t)
	if p.Counts.InSub != 3 {
		t.Fatalf("counts after recovery %+v", p.Counts)
	}
}

// TestSelfuseKidsMerge covers the external pool: sync, list add,
// subscription merge in all three formats, and the delisted path.
func TestSelfuseKidsMerge(t *testing.T) {
	f := setupSelfuse(t)

	kidsBody := "vless://11111111-2222-3333-4444-555555555555@hk.example.com:443?security=tls&sni=hk.example.com#HK%20kids\n" +
		"ss://YWVzLTI1Ni1nY206cGFzc3dvcmQ@ss.example.com:8388#SS%20kids"
	var kidsCurrent atomic.Value
	kidsCurrent.Store(kidsBody)
	kidsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString([]byte(kidsCurrent.Load().(string)))))
	}))
	defer kidsSrv.Close()
	if err := db.SetSetting(f.d, settingKidsSubURL, kidsSrv.URL); err != nil {
		t.Fatal(err)
	}

	res, err := f.admin.Post(f.ts.URL+"/api/me/selfuse/enable", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	decodeRes(t, res, nil)
	res, err = f.admin.Post(f.ts.URL+"/api/me/selfuse/kids-sync", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	var p selfusePayloadT
	decodeRes(t, res, &p)
	if !p.Pool.Kids.Status.Configured || !p.Pool.Kids.Status.OK || p.Pool.Kids.Status.Count != 2 {
		t.Fatalf("kids status %+v", p.Pool.Kids.Status)
	}
	if len(p.Pool.Kids.Nodes) != 2 {
		t.Fatalf("kids pool %+v", p.Pool.Kids.Nodes)
	}
	var hkKey string
	for _, n := range p.Pool.Kids.Nodes {
		if n.Name == "HK kids" {
			hkKey = n.Key
		}
	}
	if hkKey == "" {
		t.Fatalf("HK kids key not found in %+v", p.Pool.Kids.Nodes)
	}

	p = f.putList(t, []string{itoa(f.idA), hkKey})
	if p.Counts.List != 2 || p.Counts.InSub != 2 || p.Counts.Kids != 1 {
		t.Fatalf("counts with kids entry %+v", p.Counts)
	}
	uriSub := f.subText(t, "uri")
	if !strings.Contains(uriSub, "hk.example.com:443") || !strings.Contains(uriSub, ":8443") || strings.Contains(uriSub, ":8444") {
		t.Fatalf("uri sub with kids %s", uriSub)
	}
	clash := f.subText(t, "clash")
	if !strings.Contains(clash, "hk.example.com") || !strings.Contains(clash, "type: vless") {
		t.Fatalf("clash sub with kids missing external proxy:\n%s", clash)
	}
	sing := f.subText(t, "singbox")
	if !strings.Contains(sing, "hk.example.com") || !strings.Contains(sing, `"vless"`) {
		t.Fatalf("singbox sub with kids missing external outbound:\n%s", sing)
	}

	// kids drops the node: it stays in the list, labelled, out of the sub.
	kidsCurrent.Store("ss://YWVzLTI1Ni1nY206cGFzc3dvcmQ@ss.example.com:8388#SS%20kids")
	res, err = f.admin.Post(f.ts.URL+"/api/me/selfuse/kids-sync", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	decodeRes(t, res, &p)
	if p.Counts.List != 2 || p.Counts.InSub != 1 {
		t.Fatalf("counts after delist %+v", p.Counts)
	}
	for _, row := range p.List {
		if row.Kind == "kids" && (row.Available || row.Reason != "kids 订阅里已下架") {
			t.Fatalf("delisted kids row %+v", row)
		}
	}
	if sub := f.subText(t, "uri"); strings.Contains(sub, "hk.example.com") {
		t.Fatalf("delisted node still in sub %s", sub)
	}

	// Starred writes in list mode become list writes and keep kids entries.
	star, _ := json.Marshal(map[string]any{"inbound_ids": []int64{f.idB}})
	res = doJSON(t, f.admin, http.MethodPut, f.ts.URL+"/api/me/starred", star)
	decodeRes(t, res, nil)
	p = f.payload(t)
	if p.Counts.Local != 1 || p.Counts.Kids != 1 {
		t.Fatalf("counts after starred compat write %+v", p.Counts)
	}
}

// TestSelfuseAdminOnlyAndTransit: regular users are refused, and the
// admin can build + probe his own personal forwards (no more 403).
func TestSelfuseAdminOnlyAndTransit(t *testing.T) {
	f := setupSelfuse(t)

	res, err := f.alice.Get(f.ts.URL + "/api/me/selfuse")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("alice selfuse %d, want 403", res.StatusCode)
	}

	// Admin creates a personal chain forward on a platform entry.
	body, _ := json.Marshal(map[string]any{
		"entry_inbound_id": f.idA,
		"kind":             "chain",
		"name":             "我的链",
		"exit_uri":         "ss://YWVzLTI1Ni1nY206cGFzc3dvcmQ@land.example.com:8388#land",
	})
	res, err = f.admin.Post(f.ts.URL+"/api/me/forwards", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var created struct {
		Forward struct {
			ID   int64          `json:"id"`
			Kind string         `json:"kind"`
			Topo map[string]any `json:"topo"`
		} `json:"forward"`
	}
	decodeRes(t, res, &created)
	if created.Forward.ID == 0 {
		t.Fatal("admin personal forward not created")
	}

	res, err = f.admin.Get(f.ts.URL + "/api/me/forwards")
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Entries []struct {
			ID int64 `json:"id"`
		} `json:"entries"`
		Forwards []struct {
			ID   int64          `json:"id"`
			Name string         `json:"name"`
			Topo map[string]any `json:"topo"`
		} `json:"forwards"`
	}
	decodeRes(t, res, &list)
	if len(list.Entries) == 0 {
		t.Fatal("admin transit entries empty")
	}
	if len(list.Forwards) != 1 || list.Forwards[0].Topo == nil {
		t.Fatalf("admin forwards %+v", list.Forwards)
	}
	segs, _ := list.Forwards[0].Topo["segs"].([]any)
	if len(segs) == 0 {
		t.Fatalf("topo segs empty %+v", list.Forwards[0].Topo)
	}

	// Probe must not be the old admin 403.
	res = doJSON(t, f.admin, http.MethodPost, f.ts.URL+"/api/me/forwards/"+itoa(created.Forward.ID)+"/probe", nil)
	res.Body.Close()
	if res.StatusCode == http.StatusForbidden {
		t.Fatal("admin personal forward probe still 403")
	}
}
