package db

import "testing"

// Weekly scan 2026-12-21 (BUG-11 expansion): tables added after the
// original backup table list — traffic_monthly (0036), todo_dismissals
// (0033), ts_users/ts_devices (0038) — must round-trip through a
// backup, and state tables that are NOT backed up (probe history,
// stats frame dedup, pipeline watermark) must be wiped on restore so
// pre-restore rows cannot attach to restored entities by id.
func TestBackupCoversPost0032Tables(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	u, err := CreateUser(d, "alice", "hash", "admin", "")
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`INSERT INTO traffic_monthly(user_id, inbound_id, month, up, down) VALUES(?, 7, '2026-01', 100, 200)`,
		`INSERT INTO todo_dismissals(rule_key, fingerprint, title, text, dismissed_at) VALUES('r','f','t','x', 1)`,
		`INSERT INTO ts_users(user_id, hs_user_id, hs_name, desktop_key, desktop_key_exp) VALUES(?, 42, 'alice-ts', 'key-1', 999)`,
		`INSERT INTO ts_devices(user_id, hs_node_id, node_key, name) VALUES(?, '55', 'nodekey:x', 'pc')`,
		`INSERT INTO probe_results(target_type, target_id, ts, ok) VALUES('node', 7, 1, 1)`,
		`INSERT INTO stats_frames(server_id, frame_id, created_at) VALUES(1, 'frame-a', 1)`,
	}
	_ = u
	for _, q := range stmts {
		if _, err := d.Exec(q, u.ID); err != nil {
			// ts_users/ts_devices/traffic_monthly take the user id as
			// first arg; the fixed-arg statements ignore it.
			if _, err2 := d.Exec(q); err2 != nil {
				t.Fatalf("%s: %v / %v", q, err, err2)
			}
		}
	}

	snap, err := Export(d, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"traffic_monthly", "todo_dismissals", "ts_users", "ts_devices"} {
		if len(snap.Tables[tbl]) != 1 {
			t.Fatalf("snapshot missing %s: %v", tbl, snap.Tables[tbl])
		}
	}

	// Mutate live state: change a backed-up row, add stale rows to the
	// non-backed-up state tables.
	if _, err := d.Exec(`UPDATE ts_users SET desktop_key='key-STALE' WHERE user_id=?`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO probe_results(target_type, target_id, ts, ok) VALUES('node', 8, 2, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO stats_frames(server_id, frame_id, created_at) VALUES(1, 'frame-b', 2)`); err != nil {
		t.Fatal(err)
	}

	if err := Import(d, snap); err != nil {
		t.Fatal(err)
	}

	var key string
	if err := d.QueryRow(`SELECT desktop_key FROM ts_users WHERE user_id=?`, u.ID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	if key != "key-1" {
		t.Fatalf("desktop_key after restore = %q, want key-1", key)
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM traffic_monthly`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("traffic_monthly rows = %d, %v", n, err)
	}
	if err := d.QueryRow(`SELECT COUNT(*) FROM ts_devices`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("ts_devices rows = %d, %v", n, err)
	}
	if err := d.QueryRow(`SELECT COUNT(*) FROM probe_results`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("probe_results rows after restore = %d, %v (want wiped)", n, err)
	}
	if err := d.QueryRow(`SELECT COUNT(*) FROM stats_frames`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("stats_frames rows after restore = %d, %v (want wiped)", n, err)
	}
}
