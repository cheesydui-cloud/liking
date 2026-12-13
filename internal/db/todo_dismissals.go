package db

import (
	"database/sql"
	"time"
)

// TodoDismissal is one "mark as handled" record for a duty-desk todo.
// The fingerprint pins the dismissal to the exact set of objects that
// matched the rule when it was dismissed (see server fingerprinting);
// a different set is a different fingerprint and is not silenced.
type TodoDismissal struct {
	RuleKey     string `json:"rule_key"`
	Fingerprint string `json:"fingerprint"`
	Title       string `json:"title"`
	Text        string `json:"text"`
	DismissedAt int64  `json:"dismissed_at"`
}

// DismissTodo records (or refreshes) a dismissal.
func DismissTodo(d *sql.DB, ruleKey, fingerprint, title, text string, at time.Time) error {
	_, err := d.Exec(`INSERT INTO todo_dismissals(rule_key, fingerprint, title, text, dismissed_at)
		VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(rule_key, fingerprint) DO UPDATE SET title=excluded.title, text=excluded.text, dismissed_at=excluded.dismissed_at`,
		ruleKey, fingerprint, title, text, at.Unix())
	return err
}

// RestoreTodo removes a dismissal so the todo shows again.
func RestoreTodo(d *sql.DB, ruleKey, fingerprint string) error {
	_, err := d.Exec(`DELETE FROM todo_dismissals WHERE rule_key = ? AND fingerprint = ?`, ruleKey, fingerprint)
	return err
}

// TodoDismissalKeys returns the set of "rule_key\x00fingerprint" pairs
// currently dismissed, for filtering the dashboard todo list.
func TodoDismissalKeys(d *sql.DB) (map[string]bool, error) {
	rows, err := d.Query(`SELECT rule_key, fingerprint FROM todo_dismissals`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k, f string
		if err := rows.Scan(&k, &f); err != nil {
			return nil, err
		}
		out[k+"\x00"+f] = true
	}
	return out, rows.Err()
}

// ListTodoDismissals returns dismissals made at or after `since`
// (the duty desk passes the panel-timezone start of today), newest first.
func ListTodoDismissals(d *sql.DB, since time.Time) ([]TodoDismissal, error) {
	rows, err := d.Query(`SELECT rule_key, fingerprint, title, text, dismissed_at FROM todo_dismissals
		WHERE dismissed_at >= ? ORDER BY dismissed_at DESC`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TodoDismissal{}
	for rows.Next() {
		var t TodoDismissal
		if err := rows.Scan(&t.RuleKey, &t.Fingerprint, &t.Title, &t.Text, &t.DismissedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
