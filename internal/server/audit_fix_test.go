package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"liking/internal/db"
)

// BUG-03: batch extend must not report success when the user_packages
// expiry sync fails — UserAccessOK reads both expiry copies, so the
// user would stay blocked behind a "successful" renewal.
func TestBatchExtendReportsPackageExpiryFailure(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	hash, err := HashPassword("secret12")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateUser(d, "admin", hash, "admin", ""); err != nil {
		t.Fatal(err)
	}
	u, err := db.CreateUser(d, "alice", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := db.CreatePackage(d, "std", 0, 30, 0, "oneway")
	if err != nil {
		t.Fatal(err)
	}
	oldExpiry := time.Now().Add(24 * time.Hour).Unix()
	if err := db.BindUserPackage(d, u.ID, pkg.ID, oldExpiry); err != nil {
		t.Fatal(err)
	}
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ts := httptest.NewServer(s.Router())
	defer ts.Close()
	c := v0219login(t, ts, "admin", "secret12")

	// Make the user_packages half of SetPackageExpiry fail.
	if _, err := d.Exec(`CREATE TRIGGER fail_up_update BEFORE UPDATE ON user_packages
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"ids": []int64{u.ID}, "action": "extend", "days": 30})
	res, err := c.Post(ts.URL+"/api/users/batch", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		OK    int `json:"ok"`
		Users []struct {
			ID    int64  `json:"id"`
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		} `json:"users"`
	}
	decodeRes(t, res, &out)
	if out.OK != 0 || len(out.Users) != 1 || out.Users[0].OK || out.Users[0].Error == "" {
		t.Fatalf("batch extend reported success despite package expiry failure: %+v", out)
	}
	var exp int64
	if err := d.QueryRow(`SELECT expires_at FROM user_packages WHERE user_id=?`, u.ID).Scan(&exp); err != nil {
		t.Fatal(err)
	}
	if exp != oldExpiry {
		t.Fatalf("user_packages expiry moved to %d, want unchanged %d", exp, oldExpiry)
	}
}

// BUG-05: settings save validates everything before writing anything,
// and a write failure is reported (naming the key) instead of ok:true.
func TestPutSettingsValidatesFirstAndReportsWriteFailure(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	hash, err := HashPassword("secret12")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateUser(d, "admin", hash, "admin", ""); err != nil {
		t.Fatal(err)
	}
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ts := httptest.NewServer(s.Router())
	defer ts.Close()
	c := v0219login(t, ts, "admin", "secret12")

	put := func(payload map[string]any) (int, string) {
		t.Helper()
		body, _ := json.Marshal(payload)
		req, err := http.NewRequest(http.MethodPut, ts.URL+"/api/settings", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(res.Body)
		return res.StatusCode, buf.String()
	}

	// Invalid timezone + valid panel_name: 400 and nothing is written.
	code, _ := put(map[string]any{"panel_name": "新面板", "timezone": "Not/AZone"})
	if code != http.StatusBadRequest {
		t.Fatalf("invalid timezone status = %d, want 400", code)
	}
	if v, _ := db.GetSetting(d, "panel_name"); v == "新面板" {
		t.Fatal("panel_name was written before validation of the whole request passed")
	}

	// A failing write must surface as an error naming the setting.
	if _, err := d.Exec(`CREATE TRIGGER fail_settings_insert BEFORE INSERT ON settings
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	code, body := put(map[string]any{"admin_cidrs": "10.0.0.0/8"})
	if code == http.StatusOK {
		t.Fatalf("write failure still reported success: %d %s", code, body)
	}
	if !strings.Contains(body, "admin_cidrs") {
		t.Fatalf("error does not name the failed setting: %s", body)
	}
	if _, err := d.Exec(`DROP TRIGGER fail_settings_insert`); err != nil {
		t.Fatal(err)
	}

	// Happy path still saves.
	code, body = put(map[string]any{"admin_cidrs": "10.0.0.0/8"})
	if code != http.StatusOK {
		t.Fatalf("valid save status = %d: %s", code, body)
	}
	if v, _ := db.GetSetting(d, "admin_cidrs"); v != "10.0.0.0/8" {
		t.Fatalf("admin_cidrs = %q, want saved value", v)
	}
}

// BUG-06: when the periodic traffic reset fails, enforce must skip the
// user for that round — not zero the in-memory copy and provision the
// (DB-)over-quota user back on.
func TestEnforceSkipsUserWhenResetFails(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	tok, err := db.RandomHex(8)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := db.CreateServer(d, "entry", "1.1.1.1", tok)
	if err != nil {
		t.Fatal(err)
	}
	in, err := db.CreateInbound(d, &db.Inbound{
		ServerID: srv.ID, Name: "v", Profile: "vless", Protocol: "vless",
		Network: "tcp", Security: "none", Core: "xray", Listen: "0.0.0.0",
		Port: 443, Enabled: true, Settings: "{}", LineKind: "direct",
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = in
	pkg, err := db.CreatePackage(d, "std", 0, 30, 0, "oneway")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetPackageServers(d, pkg.ID, []int64{srv.ID}); err != nil {
		t.Fatal(err)
	}
	u, err := db.CreateUser(d, "bob", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BindUserPackage(d, u.ID, pkg.ID, time.Now().Add(30*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	nowT := db.ClockNow(d)
	u, _ = db.GetUser(d, u.ID)
	u.TrafficResetDay = nowT.Day()
	if err := db.UpdateUser(d, u); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE users SET cycle_start=? WHERE id=?`, nowT.Add(-48*time.Hour).Unix(), u.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.AddUserTraffic(d, u.ID, 500, 0); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: d, Hub: NewHub(d), kickWant: map[int64]bool{}, kickRun: map[int64]bool{}}

	// ResetUserTraffic (an UPDATE on users) now fails.
	if _, err := d.Exec(`CREATE TRIGGER fail_users_update BEFORE UPDATE ON users
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	s.enforceOnce()
	clients, err := db.ListClientsByUser(d, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) != 0 {
		t.Fatalf("user was provisioned despite the failed reset: %d clients", len(clients))
	}
	fresh, _ := db.GetUser(d, u.ID)
	if fresh.UsedUp != 500 {
		t.Fatalf("DB usage changed despite failed reset: %d", fresh.UsedUp)
	}

	// Once the write works again the round resets and provisions.
	if _, err := d.Exec(`DROP TRIGGER fail_users_update`); err != nil {
		t.Fatal(err)
	}
	s.enforceOnce()
	fresh, _ = db.GetUser(d, u.ID)
	if fresh.UsedUp != 0 {
		t.Fatalf("usage not reset after recovery: %d", fresh.UsedUp)
	}
	clients, err = db.ListClientsByUser(d, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) == 0 {
		t.Fatal("user not provisioned after successful reset")
	}
}
