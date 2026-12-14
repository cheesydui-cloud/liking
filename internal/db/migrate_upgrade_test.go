package db

import (
	"database/sql"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Regression coverage for the upgrade path (report item 19): a database
// created by an older release — only the migrations up to some cutoff
// applied, with real rows in the 0001-era tables — must migrate cleanly
// to the current schema through the exact production entry point
// (Open -> migrate), keep its old data, and gain every later table and
// column. Before this test the suite only ever migrated an empty DB.

func allMigrationNames(t *testing.T) []string {
	t.Helper()
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatal("no migrations embedded")
	}
	return names
}

// buildLegacyDB writes a database at path whose schema is exactly the
// state after applying migrations up to and including cutoff, seeded
// with rows written against the 0001 column layout (the layout every
// later migration must preserve).
func buildLegacyDB(t *testing.T, path, cutoff string) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	defer raw.Close()
	if _, err := raw.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	applied := 0
	for _, name := range allMigrationNames(t) {
		if name > cutoff {
			break
		}
		if err := applyMigration(raw, name); err != nil {
			t.Fatalf("apply legacy migration %s: %v", name, err)
		}
		applied++
	}
	if applied == 0 {
		t.Fatalf("cutoff %s applied no migrations", cutoff)
	}
	seed := []string{
		`INSERT INTO users(username, password_hash, role, remark, enabled, expires_at, traffic_limit, used_up, used_down, cycle_start, sub_token, created_at)
		 VALUES('legacy_admin', 'legacy-hash', 'admin', 'old remark', 1, 0, NULL, 111, 222, 1000, 'legacy-sub-token', 1000)`,
		`INSERT INTO servers(name, public_host, token, online, last_seen, agent_ver, os, arch, connect_ip, config_rev, created_at)
		 VALUES('legacy-node', '1.2.3.4', 'legacy-server-token', 1, 999, '0.0.1', 'linux', 'amd64', '1.2.3.4', 'rev1', 1000)`,
		`INSERT INTO packages(name, traffic_bytes, cycle_days, reset_day, direction, created_at)
		 VALUES('legacy-pkg', 4096, 30, 0, 'oneway', 1000)`,
		`INSERT INTO traffic_daily(day, user_id, inbound_id, up, down) VALUES('2026-01-01', 1, 1, 500, 600)`,
		`INSERT INTO settings(key, value) VALUES('panel_name', 'legacy-panel')`,
	}
	for _, q := range seed {
		if _, err := raw.Exec(q); err != nil {
			t.Fatalf("seed at cutoff %s: %v", cutoff, err)
		}
	}
}

func tableExists(t *testing.T, d *sql.DB, table string) bool {
	t.Helper()
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func columnExists(t *testing.T, d *sql.DB, table, column string) bool {
	t.Helper()
	rows, err := d.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt any
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		if name == column {
			return true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return false
}

func TestMigrateUpgradeFromLegacySchemas(t *testing.T) {
	all := allMigrationNames(t)
	cutoffs := []string{
		"0001_init.sql",
		"0012_traffic_hourly.sql",
		"0025_traffic_forward.sql",
		"0033_todo_dismissals.sql",
	}
	for _, cutoff := range cutoffs {
		t.Run(cutoff, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "panel.db")
			buildLegacyDB(t, path, cutoff)

			// Production upgrade path: opening the old DB with the
			// current binary must apply every remaining migration.
			d, err := Open(path)
			if err != nil {
				t.Fatalf("open legacy db (cutoff %s): %v", cutoff, err)
			}

			var appliedCount int
			if err := d.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&appliedCount); err != nil {
				t.Fatal(err)
			}
			if appliedCount != len(all) {
				t.Fatalf("applied %d migrations, want %d", appliedCount, len(all))
			}
			for _, name := range all {
				var v string
				if err := d.QueryRow(`SELECT version FROM schema_migrations WHERE version = ?`, name).Scan(&v); err != nil {
					t.Fatalf("migration %s not recorded: %v", name, err)
				}
			}

			// Old data survives untouched.
			var username, subToken string
			var usedUp, usedDown int64
			if err := d.QueryRow(`SELECT username, sub_token, used_up, used_down FROM users WHERE id = 1`).
				Scan(&username, &subToken, &usedUp, &usedDown); err != nil {
				t.Fatal(err)
			}
			if username != "legacy_admin" || subToken != "legacy-sub-token" || usedUp != 111 || usedDown != 222 {
				t.Fatalf("user row mangled: %q %q %d %d", username, subToken, usedUp, usedDown)
			}
			var srvName string
			if err := d.QueryRow(`SELECT name FROM servers WHERE token = 'legacy-server-token'`).Scan(&srvName); err != nil || srvName != "legacy-node" {
				t.Fatalf("server row %q %v", srvName, err)
			}
			var pkgBytes int64
			if err := d.QueryRow(`SELECT traffic_bytes FROM packages WHERE name = 'legacy-pkg'`).Scan(&pkgBytes); err != nil || pkgBytes != 4096 {
				t.Fatalf("package row %d %v", pkgBytes, err)
			}
			var up, down int64
			if err := d.QueryRow(`SELECT up, down FROM traffic_daily WHERE day = '2026-01-01' AND user_id = 1`).Scan(&up, &down); err != nil || up != 500 || down != 600 {
				t.Fatalf("traffic_daily row %d %d %v", up, down, err)
			}
			var panelName string
			if err := d.QueryRow(`SELECT value FROM settings WHERE key = 'panel_name'`).Scan(&panelName); err != nil || panelName != "legacy-panel" {
				t.Fatalf("settings row %q %v", panelName, err)
			}

			// Key tables and columns added after the cutoff are in place.
			for _, table := range []string{"stats_frames", "todo_dismissals", "probe_results", "probe_rollup_hour", "server_metrics_min", "traffic_hourly"} {
				if !tableExists(t, d, table) {
					t.Fatalf("table %s missing after upgrade from %s", table, cutoff)
				}
			}
			for _, col := range [][2]string{
				{"users", "password_plain"},     // 0008
				{"servers", "disable_ipv6"},     // 0013
				{"packages", "price_cents"},     // 0030
				{"servers", "region_auto"},      // 0031
				{"package_inbounds", "transit"}, // 0022
				{"inbounds", "owner_user_id"},   // 0022
			} {
				if !columnExists(t, d, col[0], col[1]) {
					t.Fatalf("column %s.%s missing after upgrade from %s", col[0], col[1], cutoff)
				}
			}

			// The upgraded DB is fully usable through the normal API.
			u, err := GetUser(d, 1)
			if err != nil || u == nil || u.Username != "legacy_admin" {
				t.Fatalf("GetUser after upgrade: %+v %v", u, err)
			}
			if err := d.Close(); err != nil {
				t.Fatal(err)
			}

			// Re-opening (the "restart after upgrade" case) is a no-op
			// and keeps the data.
			d2, err := Open(path)
			if err != nil {
				t.Fatalf("reopen upgraded db: %v", err)
			}
			defer d2.Close()
			var n int
			if err := d2.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil || n != len(all) {
				t.Fatalf("after reopen: %d migrations, %v", n, err)
			}
			if err := d2.QueryRow(`SELECT COUNT(*) FROM users WHERE username = 'legacy_admin'`).Scan(&n); err != nil || n != 1 {
				t.Fatalf("after reopen: legacy user count %d, %v", n, err)
			}
		})
	}
}

// The newest migration itself is part of the upgrade contract: a DB at
// 0033 (the state right before the v0.10.1 traffic-idempotency fix) must
// gain stats_frames without disturbing rows written by the old binary.
func TestMigrateUpgrade0033ToCurrentKeepsStatsFramesEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	buildLegacyDB(t, path, "0033_todo_dismissals.sql")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if !tableExists(t, d, "stats_frames") {
		t.Fatal("stats_frames missing after 0033 -> current upgrade")
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM stats_frames`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("stats_frames rows %d, %v", n, err)
	}
}
