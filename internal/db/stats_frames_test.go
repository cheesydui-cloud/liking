package db

import (
	"testing"
)

// T-01, audit drill E: a stats frame (1000/500) whose batch landed but
// whose ack was lost is re-delivered by the agent. The frame record
// and the traffic writes share one transaction, so the re-delivery
// is recognised and skipped — used stays 1000/500 instead of doubling
// to 2000/1000.
func TestAddTrafficBatchIdempotentDuplicateFrame(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := CreateUser(d, "frameuser", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	day := ClockDay(d)
	items := []TrafficWrite{{UserID: u.ID, InboundID: 1, BilledUp: 1000, BilledDown: 500, RawUp: 1000, RawDown: 500}}

	applied, err := AddTrafficBatchIdempotent(d, day, items, 7, "frame-aaa")
	if err != nil || !applied {
		t.Fatalf("first delivery applied=%v err=%v", applied, err)
	}
	applied, err = AddTrafficBatchIdempotent(d, day, items, 7, "frame-aaa")
	if err != nil || applied {
		t.Fatalf("duplicate delivery applied=%v err=%v, want applied=false", applied, err)
	}
	got, err := GetUser(d, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.UsedUp != 1000 || got.UsedDown != 500 {
		t.Fatalf("used = %d/%d, want exactly 1000/500 (no double-bill)", got.UsedUp, got.UsedDown)
	}

	// A different frame is a different interval and bills normally.
	applied, err = AddTrafficBatchIdempotent(d, day, items, 7, "frame-bbb")
	if err != nil || !applied {
		t.Fatalf("new frame applied=%v err=%v", applied, err)
	}
	// The same frame ID from a different server is a different frame.
	applied, err = AddTrafficBatchIdempotent(d, day, items, 8, "frame-aaa")
	if err != nil || !applied {
		t.Fatalf("other server applied=%v err=%v", applied, err)
	}
	got, _ = GetUser(d, u.ID)
	if got.UsedUp != 3000 || got.UsedDown != 1500 {
		t.Fatalf("used = %d/%d, want 3000/1500 after two more frames", got.UsedUp, got.UsedDown)
	}
}

// The frame record must roll back with a failed batch: if the traffic
// write fails, the same frame ID has to bill on the agent's retry —
// a record without its batch would silently swallow the interval.
func TestAddTrafficBatchIdempotentFailureLeavesNoRecord(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := CreateUser(d, "framefail", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	day := ClockDay(d)
	items := []TrafficWrite{{UserID: u.ID, InboundID: 1, BilledUp: 100, BilledDown: 50, RawUp: 100, RawDown: 50}}
	if _, err := d.Exec(`CREATE TRIGGER fail_users_update BEFORE UPDATE ON users
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := AddTrafficBatchIdempotent(d, day, items, 7, "frame-x"); err == nil {
		t.Fatal("expected the injected failure to surface")
	}
	if _, err := d.Exec(`DROP TRIGGER fail_users_update`); err != nil {
		t.Fatal(err)
	}
	applied, err := AddTrafficBatchIdempotent(d, day, items, 7, "frame-x")
	if err != nil || !applied {
		t.Fatalf("retry after failure applied=%v err=%v, want applied=true", applied, err)
	}
	got, _ := GetUser(d, u.ID)
	if got.UsedUp != 100 || got.UsedDown != 50 {
		t.Fatalf("used = %d/%d, want 100/50", got.UsedUp, got.UsedDown)
	}
}
