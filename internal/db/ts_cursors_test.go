package db

import "testing"

// S-04 (weekly scan 2026-12-21): TS billing cursors persist and
// commit atomically with the traffic batch they produced.
func TestCommitTSBillingRoundTrip(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := CreateUser(d, "tscur", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	day := ClockDay(d)
	items := []TrafficWrite{{UserID: u.ID, InboundID: 9, BilledUp: 100, BilledDown: 200, RawUp: 100, RawDown: 200}}
	cursors := []TSCursor{
		{ServerID: 7, DeviceID: 11, Rx: 1500, Tx: 2600},
		{ServerID: 7, DeviceID: 12, Rx: 10, Tx: 20, PendingReset: true, PendingRx: 10, PendingTx: 20},
	}
	if err := CommitTSBilling(d, day, items, cursors); err != nil {
		t.Fatal(err)
	}
	got, err := GetUser(d, u.ID)
	if err != nil || got == nil {
		t.Fatalf("user: %v %v", got, err)
	}
	if got.UsedUp != 100 || got.UsedDown != 200 {
		t.Fatalf("billed up=%d down=%d, want 100/200", got.UsedUp, got.UsedDown)
	}
	rows, err := LoadTSCursors(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("cursors = %d, want 2", len(rows))
	}
	byDev := map[int64]TSCursor{}
	for _, r := range rows {
		byDev[r.DeviceID] = r
	}
	if c := byDev[11]; c.Rx != 1500 || c.Tx != 2600 || c.PendingReset {
		t.Fatalf("cursor 11: %+v", c)
	}
	if c := byDev[12]; c.Rx != 10 || c.Tx != 20 || !c.PendingReset || c.PendingRx != 10 || c.PendingTx != 20 {
		t.Fatalf("cursor 12: %+v", c)
	}

	// A cursor-only commit (baseline / reset-transition frames bill
	// nothing) still persists, and upserts overwrite in place.
	if err := CommitTSBilling(d, day, nil, []TSCursor{{ServerID: 7, DeviceID: 11, Rx: 1600, Tx: 2700}}); err != nil {
		t.Fatal(err)
	}
	rows, err = LoadTSCursors(d)
	if err != nil || len(rows) != 2 {
		t.Fatalf("after upsert: %d rows, %v", len(rows), err)
	}
	for _, r := range rows {
		if r.DeviceID == 11 && (r.Rx != 1600 || r.Tx != 2700) {
			t.Fatalf("cursor 11 after upsert: %+v", r)
		}
	}
	got, _ = GetUser(d, u.ID)
	if got.UsedUp != 100 || got.UsedDown != 200 {
		t.Fatalf("cursor-only commit billed: up=%d down=%d", got.UsedUp, got.UsedDown)
	}

	// Empty commit is a no-op.
	if err := CommitTSBilling(d, day, nil, nil); err != nil {
		t.Fatal(err)
	}
}
