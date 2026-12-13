package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"liking/internal/db"
)

func todoByKey(todos []dashTodo, key string) *dashTodo {
	for i := range todos {
		if todos[i].Key == key {
			return &todos[i]
		}
	}
	return nil
}

func TestDashboardTodosRules(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().Unix()

	servers := []*db.Server{
		{Name: "off9", Online: 0, LastSeen: now - 9*60},                                   // <10min: no trigger
		{Name: "off11", Online: 0, LastSeen: now - 11*60},                                 // trigger
		{Name: "off60", Online: 0, LastSeen: now - 3600},                                  // trigger
		{Name: "on", Online: 1, LastSeen: now - 3600},                                     // online: no trigger
		{Name: "clock29", Online: 1, LastSeen: now, HasClock: true, ClockSkewMS: 29000},   // no trigger
		{Name: "clock31", Online: 1, LastSeen: now, HasClock: true, ClockSkewMS: -31000},  // trigger (abs)
		{Name: "noclock", Online: 1, LastSeen: now, HasClock: false, ClockSkewMS: 999999}, // no clock data: no trigger
		{Name: "upg1", Online: 1, LastSeen: now, NeedsUpgrade: true},
		{Name: "upg2", Online: 1, LastSeen: now, NeedsUpgrade: true},
		{Name: "srv29d", Online: 1, LastSeen: now, ExpiresAt: now + 29*86400}, // trigger
		{Name: "srv31d", Online: 1, LastSeen: now, ExpiresAt: now + 31*86400}, // no trigger
		{Name: "srvpast", Online: 1, LastSeen: now, ExpiresAt: now - 100},     // already past: not "expiring"
		{Name: "new1", Online: 0, LastSeen: 0},
		{Name: "new2", Online: 0, LastSeen: 0},
	}
	users := []*db.User{
		{ID: 1, Username: "explive", Role: "user", Enabled: true, ExpiresAt: now - 60},   // expired + live: trigger
		{ID: 2, Username: "expnolive", Role: "user", Enabled: true, ExpiresAt: now - 60}, // expired, no live: restricted out
		{ID: 3, Username: "expdisabled", Role: "user", Enabled: false, ExpiresAt: now - 60},
		{ID: 4, Username: "admin", Role: "admin", Enabled: true, ExpiresAt: now - 60},
		{ID: 5, Username: "q100", Role: "user", Enabled: true, QuotaRatio: 100},
		{ID: 6, Username: "q95", Role: "user", Enabled: true, QuotaRatio: 95},
		{ID: 7, Username: "q90", Role: "user", Enabled: true, QuotaRatio: 90},
		{ID: 8, Username: "q89", Role: "user", Enabled: true, QuotaRatio: 89},
		{ID: 9, Username: "soon3", Role: "user", Enabled: true, ExpiresAt: now + 3*86400},
		{ID: 10, Username: "soon8", Role: "user", Enabled: true, ExpiresAt: now + 8*86400},
		{ID: 11, Username: "pkgsoon", Role: "user", Enabled: true, PkgExpires: now + 86400}, // soonerExpiry via package
	}
	live := map[int64]bool{1: true}
	todos := dashboardTodos(d, servers, users, live)

	check := func(key, level string, count int) *dashTodo {
		td := todoByKey(todos, key)
		if td == nil {
			t.Fatalf("missing todo %s in %+v", key, todos)
		}
		if td.Level != level || td.Count != count {
			t.Fatalf("%s = level %s count %d, want %s/%d", key, td.Level, td.Count, level, count)
		}
		return td
	}
	off := check("server_offline", "p0", 2)
	if off.To != "/network?section=instances" || !strings.Contains(off.Text, "2") {
		t.Fatalf("offline todo: %+v", off)
	}
	if len(off.Names) != 2 || off.Names[0] != "off11" || off.Names[1] != "off60" {
		t.Fatalf("offline names: %v", off.Names)
	}
	exp := check("user_expired", "p0", 1)
	if len(exp.Names) != 1 || exp.Names[0] != "explive" {
		t.Fatalf("expired should be restricted to live users: %+v", exp)
	}
	if !strings.Contains(exp.Text, "仍有连接") {
		t.Fatalf("expired text should mention live connections: %q", exp.Text)
	}
	check("user_quota_exhausted", "p0", 1)
	check("user_expiring", "p1", 2) // soon3 + pkgsoon
	check("user_quota_warn", "p1", 2)
	check("server_clock_skew", "p1", 1)
	check("agent_upgrade", "p1", 2)
	check("server_expiring", "p2", 1)
	ni := check("server_not_installed", "p2", 2)
	if len(ni.Names) != 2 {
		t.Fatalf("not-installed names: %v", ni.Names)
	}
	if len(todos) != 9 {
		t.Fatalf("want exactly 9 todos, got %+v", todos)
	}
}

func TestDashboardTodosExpiredUnrestrictedWhenNoLiveInfo(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().Unix()
	todos := dashboardTodos(d, nil, []*db.User{
		{ID: 1, Username: "a", Role: "user", Enabled: true, ExpiresAt: now - 60},
		{ID: 2, Username: "b", Role: "user", Enabled: true, PkgExpires: now - 60},
	}, nil)
	td := todoByKey(todos, "user_expired")
	if td == nil || td.Count != 2 {
		t.Fatalf("nil live map must not restrict expired rule: %+v", todos)
	}
	if strings.Contains(td.Text, "仍有连接") {
		t.Fatalf("unrestricted text must not claim live connections: %q", td.Text)
	}
}

func TestDashboardTodosSortingAndNamesCap(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	now := time.Now().Unix()
	var servers []*db.Server
	for _, n := range []string{"o1", "o2", "o3", "o4", "o5"} {
		servers = append(servers, &db.Server{Name: n, Online: 0, LastSeen: now - 3600})
	}
	for i := 0; i < 4; i++ {
		servers = append(servers, &db.Server{Name: "new", Online: 0, LastSeen: 0})
	}
	users := []*db.User{
		{Username: "q", Role: "user", Enabled: true, QuotaRatio: 100},
	}
	todos := dashboardTodos(d, servers, users, map[int64]bool{})
	if len(todos) != 3 {
		t.Fatalf("%+v", todos)
	}
	// P0 first; within P0 count desc (offline 5 before quota 1); P2 last
	// even though its count (4) beats the P0 quota count.
	if todos[0].Key != "server_offline" || todos[1].Key != "user_quota_exhausted" || todos[2].Key != "server_not_installed" {
		t.Fatalf("bad order: %+v", todos)
	}
	if len(todos[0].Names) != 3 {
		t.Fatalf("names must cap at 3: %v", todos[0].Names)
	}
}

func TestDashboardTodosEmptyIsEmptyArray(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	todos := dashboardTodos(d, nil, nil, nil)
	if todos == nil || len(todos) != 0 {
		t.Fatalf("want non-nil empty slice, got %#v", todos)
	}
	b, err := json.Marshal(todos)
	if err != nil || string(b) != "[]" {
		t.Fatalf("want [], got %s (%v)", b, err)
	}
}
