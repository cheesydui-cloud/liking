package db

import (
	"testing"
	"time"
)

// v0.11.0 #5/#7 drill: seed daily rows older than the 13-month detail
// window plus recent rows, run the retention prune, and prove that
// (a) old daily rows are folded into traffic_monthly and deleted,
// (b) lifetime totals are IDENTICAL before and after the prune,
// (c) recent rows are untouched, and (d) an audit row records the run.
func TestRetentionPruneFoldsOldMonths(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := CreateUser(d, "retention-user", "x", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := CreateServer(d, "retention-srv", "203.0.113.10", "tok")
	if err != nil {
		t.Fatal(err)
	}
	in, err := CreateInbound(d, &Inbound{ServerID: srv.ID, Name: "n1", Profile: "vless-reality-vision", Port: 443, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	oldMonth := now.AddDate(0, -14, 0)
	oldDay1 := oldMonth.Format("2006-01") + "-03"
	oldDay2 := oldMonth.Format("2006-01") + "-17"
	recentDay := now.Format("2006-01-02")
	for _, row := range []struct {
		day      string
		up, down int64
	}{
		{oldDay1, 1000, 2000},
		{oldDay2, 3000, 4000},
		{recentDay, 500, 600},
	} {
		if _, err := d.Exec(`INSERT INTO traffic_daily(day, user_id, inbound_id, up, down) VALUES(?, ?, ?, ?, ?)`,
			row.day, u.ID, in.ID, row.up, row.down); err != nil {
			t.Fatal(err)
		}
	}
	// An audit row older than 13 months must be pruned too.
	if _, err := d.Exec(`INSERT INTO audit(at, user_id, action, detail) VALUES(?, ?, 'old_action', '')`,
		now.AddDate(0, -14, 0).Unix(), u.ID); err != nil {
		t.Fatal(err)
	}

	before, err := UserInboundTrafficTotals(d, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if before[in.ID].Up != 4500 || before[in.ID].Down != 6600 {
		t.Fatalf("totals before prune = %+v, want up 4500 down 6600", before[in.ID])
	}

	if err := pruneTrafficDaily(d, now); err != nil {
		t.Fatal(err)
	}
	if err := pruneAudit(d, now); err != nil {
		t.Fatal(err)
	}

	var dailyCount int
	if err := d.QueryRow(`SELECT COUNT(*) FROM traffic_daily WHERE user_id = ?`, u.ID).Scan(&dailyCount); err != nil {
		t.Fatal(err)
	}
	if dailyCount != 1 {
		t.Fatalf("daily rows after prune = %d, want 1 (recent only)", dailyCount)
	}
	var mUp, mDown int64
	var month string
	if err := d.QueryRow(`SELECT month, up, down FROM traffic_monthly WHERE user_id = ? AND inbound_id = ?`, u.ID, in.ID).Scan(&month, &mUp, &mDown); err != nil {
		t.Fatal(err)
	}
	if month != oldMonth.Format("2006-01") || mUp != 4000 || mDown != 6000 {
		t.Fatalf("monthly fold = %s up %d down %d, want %s up 4000 down 6000", month, mUp, mDown, oldMonth.Format("2006-01"))
	}

	after, err := UserInboundTrafficTotals(d, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after[in.ID] != before[in.ID] {
		t.Fatalf("lifetime totals changed by prune: before %+v after %+v", before[in.ID], after[in.ID])
	}

	var auditRows int
	if err := d.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'traffic_retention_prune'`).Scan(&auditRows); err != nil {
		t.Fatal(err)
	}
	if auditRows != 1 {
		t.Fatalf("retention audit rows = %d, want 1", auditRows)
	}
	var oldAudit int
	if err := d.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'old_action'`).Scan(&oldAudit); err != nil {
		t.Fatal(err)
	}
	if oldAudit != 0 {
		t.Fatalf("old audit rows survived prune: %d", oldAudit)
	}

	// Second run must be a no-op for totals (idempotent fold).
	if err := pruneTrafficDaily(d, now); err != nil {
		t.Fatal(err)
	}
	again, err := UserInboundTrafficTotals(d, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again[in.ID] != before[in.ID] {
		t.Fatalf("second prune changed totals: %+v vs %+v", again[in.ID], before[in.ID])
	}
}
