package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"testing"

	"liking/internal/db"
	"liking/internal/wsproto"
)

// TestHubCPUPassthrough: stats frames carrying CPU fields must surface in
// Hub.Health; frames from old agents (no CPU fields) must leave HasCPU
// false so the UI can hide the row instead of showing a fake 0%.
func TestHubCPUPassthrough(t *testing.T) {
	h := NewHub(nil)
	ac := &agentConn{serverID: 7}
	h.mu.Lock()
	h.conns[7] = ac
	h.mu.Unlock()

	h.noteLive(ac, wsproto.Stats{HasNet: true, NetUp: 1, NetDown: 2})
	if st, ok := h.Health(7); !ok || st.HasCPU {
		t.Fatalf("old-agent frame: Health=%+v ok=%v, want HasCPU=false", st, ok)
	}

	h.noteLive(ac, wsproto.Stats{
		HasNet: true, NetUp: 1, NetDown: 2,
		HasCPU: true, CPUPercent: 42.5, CPUCores: 4, UptimeSec: 90061,
	})
	st, ok := h.Health(7)
	if !ok || !st.HasCPU || st.CPUPercent != 42.5 || st.CPUCores != 4 || st.UptimeSec != 90061 {
		t.Fatalf("new-agent frame: Health=%+v ok=%v", st, ok)
	}
}

type regionServerView struct {
	ID              int64  `json:"id"`
	RegionAuto      string `json:"region_auto"`
	RegionManual    string `json:"region_manual"`
	RegionEffective string `json:"region_effective"`
	Daily7          []struct {
		Day  string `json:"day"`
		Up   int64  `json:"up"`
		Down int64  `json:"down"`
	} `json:"daily7"`
}

func TestRegionAPIAndDaily7AndLastActive(t *testing.T) {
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
	srv, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ts := httptest.NewServer(srv.Router())
	defer ts.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	login, _ := json.Marshal(map[string]string{"username": "admin", "password": "secret12"})
	res, err := c.Post(ts.URL+"/api/login", "application/json", bytes.NewReader(login))
	if err != nil {
		t.Fatal(err)
	}
	decodeRes(t, res, nil)

	do := func(method, path string, body any) (int, []byte) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, err := http.NewRequest(method, ts.URL+path, bytes.NewReader(raw))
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
		if _, err := buf.ReadFrom(res.Body); err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, buf.Bytes()
	}

	// Create with a public IP host: region_auto is detected immediately.
	code, body := do("POST", "/api/servers", map[string]any{"name": "n1", "public_host": "8.8.8.8"})
	if code != 200 {
		t.Fatalf("create: %d %s", code, body)
	}
	var created struct {
		Server regionServerView `json:"server"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	s := created.Server
	if s.RegionAuto != "US" || s.RegionEffective != "US" || s.RegionManual != "" {
		t.Fatalf("created server region = %+v, want auto=US effective=US", s)
	}
	idPath := "/api/servers/" + strconv.FormatInt(s.ID, 10)

	// Manual override (lowercase is normalized) wins over auto.
	code, body = do("PUT", idPath, map[string]any{"region_manual": "jp"})
	if code != 200 {
		t.Fatalf("update manual: %d %s", code, body)
	}
	var updated struct {
		Server regionServerView `json:"server"`
	}
	if err := json.Unmarshal(body, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Server.RegionManual != "JP" || updated.Server.RegionEffective != "JP" || updated.Server.RegionAuto != "US" {
		t.Fatalf("after manual: %+v, want manual=JP effective=JP auto=US", updated.Server)
	}

	// Invalid code is rejected.
	if code, body := do("PUT", idPath, map[string]any{"region_manual": "XX"}); code != 400 {
		t.Fatalf("invalid region_manual: %d %s, want 400", code, body)
	}

	// Clearing manual falls back to the auto code.
	code, body = do("PUT", idPath, map[string]any{"region_manual": ""})
	if code != 200 {
		t.Fatalf("clear manual: %d %s", code, body)
	}
	if err := json.Unmarshal(body, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Server.RegionManual != "" || updated.Server.RegionEffective != "US" {
		t.Fatalf("after clear: %+v, want manual empty effective=US", updated.Server)
	}

	// Server list carries daily7 with exactly 7 zero-filled days.
	code, body = do("GET", "/api/servers", nil)
	if code != 200 {
		t.Fatalf("list servers: %d %s", code, body)
	}
	var list struct {
		Servers []regionServerView `json:"servers"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Servers) != 1 || len(list.Servers[0].Daily7) != 7 {
		t.Fatalf("daily7 = %+v", list.Servers)
	}
	today := db.ClockNow(d).Format("2006-01-02")
	if got := list.Servers[0].Daily7[6].Day; got != today {
		t.Fatalf("daily7 last day = %s, want %s", got, today)
	}

	// Users list: a user with traffic gets last_active_day, others null.
	u, err := db.CreateUser(d, "buyer", hash, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	yesterday := db.ClockNow(d).AddDate(0, 0, -1).Format("2006-01-02")
	if _, err := d.Exec(`INSERT INTO traffic_daily(day,user_id,inbound_id,up,down) VALUES(?,?,?,1,2)`,
		yesterday, u.ID, 999); err != nil {
		t.Fatal(err)
	}
	code, body = do("GET", "/api/users", nil)
	if code != 200 {
		t.Fatalf("list users: %d %s", code, body)
	}
	var users struct {
		Users []struct {
			Username      string  `json:"username"`
			LastActiveDay *string `json:"last_active_day"`
		} `json:"users"`
	}
	if err := json.Unmarshal(body, &users); err != nil {
		t.Fatal(err)
	}
	seen := map[string]*string{}
	for _, x := range users.Users {
		seen[x.Username] = x.LastActiveDay
	}
	if seen["buyer"] == nil || *seen["buyer"] != yesterday {
		t.Fatalf("buyer last_active_day = %v, want %s", seen["buyer"], yesterday)
	}
	if v, present := seen["admin"]; !present || v != nil {
		t.Fatalf("admin last_active_day = %v present=%v, want JSON null", v, present)
	}
}
