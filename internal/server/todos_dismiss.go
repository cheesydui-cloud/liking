package server

import (
	"database/sql"
	"net/http"
	"time"

	"liking/internal/db"
)

// "Mark as handled" for duty-desk todos (v0.8.1). Dismissals live in
// todo_dismissals keyed by (rule_key, fingerprint), where the
// fingerprint is the rule key plus the sorted ids of the objects that
// matched when dismissed. The dashboard filters its todo list against
// the dismissal set: the same object set stays hidden on every device,
// and a new object matching the rule changes the fingerprint so the
// todo reappears instead of being swallowed by an old dismissal.
// This only affects the todos display — dashboardAlerts (the bell) is
// a separate pipeline and is untouched.

// filterDismissedTodos drops todos whose (key, fingerprint) has been
// dismissed. A DB error keeps the full list (fail visible, not silent).
func filterDismissedTodos(d *sql.DB, todos []dashTodo) []dashTodo {
	if len(todos) == 0 {
		return todos
	}
	keys, err := db.TodoDismissalKeys(d)
	if err != nil || len(keys) == 0 {
		return todos
	}
	out := todos[:0]
	for _, t := range todos {
		if keys[t.Key+"\x00"+t.Fingerprint] {
			continue
		}
		out = append(out, t)
	}
	return out
}

type todoDismissReq struct {
	Key         string `json:"key"`
	Fingerprint string `json:"fingerprint"`
	Title       string `json:"title"`
	Text        string `json:"text"`
}

func (s *Server) handleDismissTodo(w http.ResponseWriter, r *http.Request) {
	var req todoDismissReq
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	if req.Key == "" || req.Fingerprint == "" {
		jsonErr(w, http.StatusBadRequest, "缺少待办标识")
		return
	}
	if err := db.DismissTodo(s.DB, req.Key, req.Fingerprint, req.Title, req.Text, db.ClockNow(s.DB)); err != nil {
		jsonErr(w, http.StatusInternalServerError, "标记失败: "+err.Error())
		return
	}
	jsonOK(w, map[string]any{"ok": true})
}

func (s *Server) handleRestoreTodo(w http.ResponseWriter, r *http.Request) {
	var req todoDismissReq
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "请求格式不对")
		return
	}
	if req.Key == "" || req.Fingerprint == "" {
		jsonErr(w, http.StatusBadRequest, "缺少待办标识")
		return
	}
	if err := db.RestoreTodo(s.DB, req.Key, req.Fingerprint); err != nil {
		jsonErr(w, http.StatusInternalServerError, "恢复失败: "+err.Error())
		return
	}
	jsonOK(w, map[string]any{"ok": true})
}

// handleListTodoDismissals returns today's dismissals (panel timezone)
// for the duty desk's "已处理" review/restore entry.
func (s *Server) handleListTodoDismissals(w http.ResponseWriter, r *http.Request) {
	now := db.ClockNow(s.DB)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	items, err := db.ListTodoDismissals(s.DB, start)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "读取已处理失败: "+err.Error())
		return
	}
	jsonOK(w, map[string]any{"dismissals": items})
}
