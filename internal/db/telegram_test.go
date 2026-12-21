package db

import "testing"

// S-01 (weekly scan 2026-12-21): wrong code submissions count
// against outstanding codes; a code is voided at TGCodeMaxFails so
// a 6-digit code cannot be brute-forced inside its TTL.
func TestTGCodeVoidedAfterMaxFails(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := CreateUser(d, "tguser", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	now := int64(1_700_000_000)
	exp := now + 600

	issue := func(code string) {
		t.Helper()
		if _, _, err := IssueTGCode(d, u.ID, TGKindBind, code, exp, now); err != nil {
			t.Fatal(err)
		}
	}
	// wrong mirrors the bot entry: a counted (distinct) wrong guess
	// takes nothing and advances every outstanding code's counter.
	wrong := func() {
		t.Helper()
		uid, _, msg, err := TakeTGCode(d, "999999", now)
		if err != nil || uid != 0 || msg != "绑定码不对" {
			t.Fatalf("wrong take: uid=%d msg=%q err=%v", uid, msg, err)
		}
		if err := NoteTGCodeWrongGuess(d, now); err != nil {
			t.Fatal(err)
		}
	}

	// Four wrong guesses: the real code still works.
	issue("123456")
	for i := 0; i < TGCodeMaxFails-1; i++ {
		wrong()
	}
	uid, kind, _, err := TakeTGCode(d, "123456", now)
	if err != nil || uid != u.ID || kind != TGKindBind {
		t.Fatalf("code after %d fails: uid=%d kind=%q err=%v", TGCodeMaxFails-1, uid, kind, err)
	}

	// Fifth wrong guess voids the code; even the correct code is
	// then refused.
	issue("234567")
	for i := 0; i < TGCodeMaxFails; i++ {
		wrong()
	}
	uid, _, msg, err := TakeTGCode(d, "234567", now)
	if err != nil || uid != 0 || msg != "绑定码不对" {
		t.Fatalf("voided code take: uid=%d msg=%q err=%v", uid, msg, err)
	}

	// Admin codes get the same protection.
	if _, _, err := IssueTGCode(d, u.ID, TGKindAdmin, "345678", exp, now); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < TGCodeMaxFails; i++ {
		wrong()
	}
	uid, _, _, err = TakeTGCode(d, "345678", now)
	if err != nil || uid != 0 {
		t.Fatalf("voided admin code take: uid=%d err=%v", uid, err)
	}

	// An expired code is consumed by the expiry path and does not
	// feed the failure counter of a fresh code.
	issue("456789")
	if _, _, err := IssueTGCode(d, u.ID, TGKindBind, "456789", exp, now); err != nil {
		t.Fatal(err)
	}
	uid, _, msg, err = TakeTGCode(d, "456789", exp+1)
	if err != nil || uid != 0 || msg == "绑定码不对" {
		t.Fatalf("expired take: uid=%d msg=%q err=%v", uid, msg, err)
	}
}
