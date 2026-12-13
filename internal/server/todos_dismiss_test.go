package server

import (
	"testing"
	"time"

	"liking/internal/db"
)

// v0.8.1 dismissal semantics: the same fingerprint stays silenced, a
// new object joining the rule changes the fingerprint and the todo
// reappears, and restoring a dismissal brings the todo back.
func TestTodoDismissalFingerprintLifecycle(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	mk := func(ids ...int64) []dashTodo {
		b := &todoBucket{key: "server_offline", level: "p0", title: "实例离线", textFmt: "%d 台"}
		for _, id := range ids {
			b.hit("srv", id)
		}
		td, ok := b.todo()
		if !ok {
			t.Fatal("bucket should produce a todo")
		}
		return []dashTodo{td}
	}

	// Same set, different hit order → same fingerprint.
	if mk(2, 1)[0].Fingerprint != mk(1, 2)[0].Fingerprint {
		t.Fatal("fingerprint must be order-independent")
	}

	base := mk(1, 2)
	if got := filterDismissedTodos(d, base); len(got) != 1 {
		t.Fatalf("before dismissal: want 1 todo, got %d", len(got))
	}
	if err := db.DismissTodo(d, base[0].Key, base[0].Fingerprint, base[0].Title, base[0].Text, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := filterDismissedTodos(d, mk(1, 2)); len(got) != 0 {
		t.Fatalf("same fingerprint after dismissal: want 0, got %d", len(got))
	}
	// A new object joins the rule → fingerprint changes → reappears.
	if got := filterDismissedTodos(d, mk(1, 2, 3)); len(got) != 1 {
		t.Fatalf("new object must reappear: want 1, got %d", len(got))
	}
	// Restore → the original set shows again.
	if err := db.RestoreTodo(d, base[0].Key, base[0].Fingerprint); err != nil {
		t.Fatal(err)
	}
	if got := filterDismissedTodos(d, mk(1, 2)); len(got) != 1 {
		t.Fatalf("after restore: want 1, got %d", len(got))
	}
	// Today's list contains a fresh dismissal.
	if err := db.DismissTodo(d, base[0].Key, base[0].Fingerprint, base[0].Title, base[0].Text, db.ClockNow(d)); err != nil {
		t.Fatal(err)
	}
	now := db.ClockNow(d)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	items, err := db.ListTodoDismissals(d, start)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].RuleKey != "server_offline" {
		t.Fatalf("today list: want the dismissal, got %+v", items)
	}
}
