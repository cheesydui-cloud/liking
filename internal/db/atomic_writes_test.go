package db

import (
	"database/sql"
	"testing"
)

// BUG-04: the multi-step writes BindUserPackage / SetPackageExpiry /
// DeletePackage / DeleteUser used to run as separate statements, so a
// failure in a later step left a half-applied state behind a success (or
// a misleading error). These tests inject a failure into the second
// write with a RAISE(ABORT) trigger and assert the first write is
// rolled back with it.

func mustExec(t *testing.T, d *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := d.Exec(q, args...); err != nil {
		t.Fatalf("exec %q: %v", q, err)
	}
}

func TestBindUserPackageRollsBackOnSecondWriteFailure(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := CreateUser(d, "bindme", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := CreatePackage(d, "p1", 0, 30, 0, "oneway")
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, d, `CREATE TRIGGER fail_users_update BEFORE UPDATE ON users
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`)
	if err := BindUserPackage(d, u.ID, pkg.ID, 1999999999); err == nil {
		t.Fatal("expected injected failure")
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM user_packages WHERE user_id=?`, u.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("user_packages row survived rollback: %d", n)
	}
	// Happy path still works once the trigger is gone.
	mustExec(t, d, `DROP TRIGGER fail_users_update`)
	if err := BindUserPackage(d, u.ID, pkg.ID, 1999999999); err != nil {
		t.Fatal(err)
	}
	fresh, err := GetUser(d, u.ID)
	if err != nil || fresh == nil {
		t.Fatalf("get user: %v", err)
	}
	if fresh.ExpiresAt != 1999999999 || fresh.PackageID == nil || *fresh.PackageID != pkg.ID {
		t.Fatalf("bind not applied: %+v", fresh)
	}
}

func TestSetPackageExpiryRollsBackOnSecondWriteFailure(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := CreateUser(d, "expme", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := CreatePackage(d, "p1", 0, 30, 0, "oneway")
	if err != nil {
		t.Fatal(err)
	}
	if err := BindUserPackage(d, u.ID, pkg.ID, 1000); err != nil {
		t.Fatal(err)
	}
	mustExec(t, d, `CREATE TRIGGER fail_up_update BEFORE UPDATE ON user_packages
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`)
	if err := SetPackageExpiry(d, u.ID, 2000); err == nil {
		t.Fatal("expected injected failure")
	}
	fresh, err := GetUser(d, u.ID)
	if err != nil || fresh == nil {
		t.Fatalf("get user: %v", err)
	}
	if fresh.ExpiresAt != 1000 {
		t.Fatalf("users.expires_at moved despite rollback: %d", fresh.ExpiresAt)
	}
	var exp int64
	if err := d.QueryRow(`SELECT expires_at FROM user_packages WHERE user_id=?`, u.ID).Scan(&exp); err != nil {
		t.Fatal(err)
	}
	if exp != 1000 {
		t.Fatalf("user_packages.expires_at = %d, want 1000", exp)
	}
}

func TestDeletePackageRollsBackOnLastWriteFailure(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := CreateUser(d, "delpkg", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := CreatePackage(d, "p1", 0, 30, 0, "oneway")
	if err != nil {
		t.Fatal(err)
	}
	if err := BindUserPackage(d, u.ID, pkg.ID, 1000); err != nil {
		t.Fatal(err)
	}
	mustExec(t, d, `CREATE TRIGGER fail_pkg_delete BEFORE DELETE ON packages
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`)
	if err := DeletePackage(d, pkg.ID); err == nil {
		t.Fatal("expected injected failure")
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM user_packages WHERE package_id=?`, pkg.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("user_packages delete was not rolled back: %d rows", n)
	}
	if _, err := GetPackage(d, pkg.ID); err != nil {
		t.Fatalf("package gone despite rollback: %v", err)
	}
}

func TestDeleteUserRollsBackOnSecondWriteFailure(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := CreateUser(d, "delme", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO tg_binds(user_id, chat_id, bound_at) VALUES(?,?,?)`, u.ID, 4242, 1000); err != nil {
		t.Fatal(err)
	}
	mustExec(t, d, `CREATE TRIGGER fail_users_delete BEFORE DELETE ON users
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`)
	if err := DeleteUser(d, u.ID); err == nil {
		t.Fatal("expected injected failure")
	}
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM tg_binds WHERE user_id=?`, u.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("tg_binds delete was not rolled back: %d rows", n)
	}
	if _, err := GetUser(d, u.ID); err != nil {
		t.Fatalf("user gone despite rollback: %v", err)
	}
}

// O-B5: settings reads are cached per database, SetSetting is
// write-through (a timezone change is visible on the very next read),
// and InvalidateSettingsCache forces a re-read.
func TestSettingsCacheWriteThroughAndInvalidate(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := SetSetting(d, "timezone", "UTC"); err != nil {
		t.Fatal(err)
	}
	if got := Timezone(d); got != "UTC" {
		t.Fatalf("Timezone = %q, want UTC", got)
	}
	// Change behind the cache's back: the cached value still wins,
	// proving reads no longer hit the table.
	mustExec(t, d, `UPDATE settings SET value='Asia/Tokyo' WHERE key='timezone'`)
	if got := Timezone(d); got != "UTC" {
		t.Fatalf("cached Timezone = %q, want UTC (cache not in use?)", got)
	}
	// A SetSetting write is visible immediately.
	if err := SetSetting(d, "timezone", "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	if got := Timezone(d); got != "Europe/Berlin" {
		t.Fatalf("Timezone after SetSetting = %q, want Europe/Berlin", got)
	}
	// Invalidation (backup restore path) re-reads the table.
	mustExec(t, d, `UPDATE settings SET value='Asia/Tokyo' WHERE key='timezone'`)
	InvalidateSettingsCache(d)
	if got := Timezone(d); got != "Asia/Tokyo" {
		t.Fatalf("Timezone after invalidate = %q, want Asia/Tokyo", got)
	}
	// A second database has an independent cache.
	d2, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	if got := Timezone(d2); got != DefaultTimezone {
		t.Fatalf("fresh DB Timezone = %q, want default %q", got, DefaultTimezone)
	}
}
