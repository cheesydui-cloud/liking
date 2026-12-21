package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"liking/internal/db"
)

type tgCapture struct {
	mu            sync.Mutex
	calls         []string
	editUnchanged bool
	failSend      bool
	failSendBody  string
}

func (c *tgCapture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	c.calls = append(c.calls, r.URL.Path+" "+string(body))
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.Contains(r.URL.Path, "getUpdates"):
		_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
	case strings.Contains(r.URL.Path, "getMe"):
		_, _ = w.Write([]byte(`{"ok":true,"result":{"username":"liking_bot"}}`))
	case strings.Contains(r.URL.Path, "answerCallbackQuery"):
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	case strings.Contains(r.URL.Path, "editMessageText"):
		c.mu.Lock()
		unchanged := c.editUnchanged
		c.mu.Unlock()
		if unchanged {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":7}}`))
	case strings.Contains(r.URL.Path, "sendMessage"):
		c.mu.Lock()
		fail := c.failSend
		body := c.failSendBody
		c.mu.Unlock()
		if fail {
			if body == "" {
				body = `{"ok":false,"description":"Bad Gateway"}`
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(body))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":7}}`))
	default:
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":7}}`))
	}
}

func (c *tgCapture) count(method string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	needle := "/" + method + " "
	for _, raw := range c.calls {
		if strings.Contains(raw, needle) {
			n++
		}
	}
	return n
}

func (c *tgCapture) texts() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, raw := range c.calls {
		if !strings.Contains(raw, "sendMessage") && !strings.Contains(raw, "editMessageText") {
			continue
		}
		i := strings.IndexByte(raw, '{')
		if i < 0 {
			continue
		}
		var body struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(raw[i:]), &body) == nil && body.Text != "" {
			out = append(out, body.Text)
		}
	}
	return out
}

func (c *tgCapture) joined() string {
	return strings.Join(c.texts(), "\n")
}

func newTGPanel(t *testing.T) (*Server, *tgCapture, *httptest.Server) {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	hash, err := HashPassword("secret12")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateUser(d, "admin", hash, "admin", ""); err != nil {
		t.Fatal(err)
	}
	tgClearOnMenu = false
	cap := &tgCapture{}
	fake := httptest.NewServer(cap)
	t.Cleanup(fake.Close)
	if err := db.SetSetting(d, "tg_api_base", fake.URL); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(d, "tg_bot_token", "123456:TESTTOKEN"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(d, "tg_admin_chat", "100"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(d, "tg_enabled", "1"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(d, "panel_url", "https://panel.example"); err != nil {
		t.Fatal(err)
	}
	srv, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv, cap, fake
}

func TestTelegramInheritedOfflineIsQuiet(t *testing.T) {
	srv, cap, _ := newTGPanel(t)
	row, err := db.CreateServer(srv.DB, "singapore", "203.0.113.40", "sg-tok")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.DB.Exec(`UPDATE servers SET online=0, last_seen=? WHERE id=?`, panelBootedAt.Unix()-86400, row.ID); err != nil {
		t.Fatal(err)
	}
	srv.tgScanServers()
	srv.tgScanServers()
	if strings.Contains(cap.joined(), "离线") {
		t.Fatalf("inherited outage was announced %s", cap.joined())
	}
	last, state, ok, err := db.TGNotifyGet(srv.DB, "server.online:"+strconv.FormatInt(row.ID, 10))
	if err != nil || !ok || state != "down" || last <= 0 {
		t.Fatalf("state not remembered: %d %q %v %v", last, state, ok, err)
	}

	srv.Hub.mu.Lock()
	srv.Hub.conns[row.ID] = &agentConn{closed: make(chan struct{})}
	srv.Hub.mu.Unlock()
	t.Cleanup(func() {
		srv.Hub.mu.Lock()
		delete(srv.Hub.conns, row.ID)
		srv.Hub.mu.Unlock()
	})
	if _, err := srv.DB.Exec(`UPDATE servers SET last_seen=? WHERE id=?`, time.Now().Unix(), row.ID); err != nil {
		t.Fatal(err)
	}
	srv.tgScanServers()
	if strings.Count(cap.joined(), "已恢复在线") != 1 {
		t.Fatalf("recovery %s", cap.joined())
	}
	srv.tgScanServers()
	if strings.Count(cap.joined(), "已恢复在线") != 1 {
		t.Fatalf("recovery repeated %s", cap.joined())
	}
}

func TestTelegramOfflineSendErrorDoesNotRepeat(t *testing.T) {
	srv, cap, _ := newTGPanel(t)
	row, err := db.CreateServer(srv.DB, "tokyo", "203.0.113.10", "tok")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.DB.Exec(`UPDATE servers SET online=0, last_seen=? WHERE id=?`, time.Now().Unix(), row.ID); err != nil {
		t.Fatal(err)
	}
	cap.failSend = true
	srv.tgScanServers()
	if cap.count("sendMessage") != 1 {
		t.Fatalf("first send %d", cap.count("sendMessage"))
	}
	srv.tgScanServers()
	if cap.count("sendMessage") != 1 {
		t.Fatalf("lost response was retried %d", cap.count("sendMessage"))
	}

	cap.failSend = false
	cap.failSendBody = `{"ok":false,"description":"Too Many Requests: retry after 5"}`
	cap.failSend = true
	if _, err := srv.DB.Exec(`DELETE FROM tg_notify_state`); err != nil {
		t.Fatal(err)
	}
	before := cap.count("sendMessage")
	srv.tgScanServers()
	if cap.count("sendMessage") != before+1 {
		t.Fatalf("rate limit send %d", cap.count("sendMessage"))
	}
	cap.failSend = false
	srv.tgScanServers()
	if cap.count("sendMessage") != before+2 {
		t.Fatalf("rate limit should retry once, got %d", cap.count("sendMessage")-before)
	}
}

func TestTelegramCommandsAndAlerts(t *testing.T) {
	srv, cap, fake := newTGPanel(t)
	alice, err := db.CreateUser(srv.DB, "alice", "x", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.DB.Exec(`UPDATE users SET enabled=1, traffic_limit=100, used_down=80, expires_at=? WHERE id=?`, time.Now().Add(48*time.Hour).Unix(), alice.ID); err != nil {
		t.Fatal(err)
	}
	row, err := db.CreateServer(srv.DB, "tokyo", "203.0.113.10", "tok")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.DB.Exec(`UPDATE servers SET online=0, last_seen=? WHERE id=?`, time.Now().Unix(), row.ID); err != nil {
		t.Fatal(err)
	}

	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/status", Chat: tgChat{ID: 300, Type: "private"}}})
	if strings.Contains(cap.joined(), "tokyo") {
		t.Fatalf("other chat saw status %s", cap.joined())
	}
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/user alice", Chat: tgChat{ID: 300, Type: "private"}}})
	if strings.Contains(cap.joined(), "套餐") {
		t.Fatalf("other chat saw user %s", cap.joined())
	}

	before := len(cap.texts())
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/status", Chat: tgChat{ID: -100, Type: "group"}}})
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/me", Chat: tgChat{ID: 9, Type: "supergroup"}}})
	if len(cap.texts()) != before {
		t.Fatalf("group was answered %s", cap.joined())
	}

	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/status", Chat: tgChat{ID: 100, Type: "private"}}})
	if !strings.Contains(cap.joined(), "tokyo") {
		t.Fatalf("admin status %s", cap.joined())
	}
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/user alice", Chat: tgChat{ID: 100, Type: "private"}}})
	if !strings.Contains(cap.joined(), "alice") || strings.Contains(cap.joined(), "secret") {
		t.Fatalf("admin user text %s", cap.joined())
	}

	code, exp, err := srv.issueTGCode(alice.ID, db.TGKindBind)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.DB.Exec(`UPDATE tg_codes SET expires_at=? WHERE code=?`, time.Now().Add(-time.Minute).Unix(), code); err != nil {
		t.Fatal(err)
	}
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/bind " + code, Chat: tgChat{ID: 200, Type: "private"}}})
	if !strings.Contains(cap.joined(), "已过期") {
		t.Fatalf("expiry %s", cap.joined())
	}
	_ = exp

	code, _, err = srv.issueTGCode(alice.ID, db.TGKindBind)
	if err != nil {
		t.Fatal(err)
	}
	again, _, err := srv.issueTGCode(alice.ID, db.TGKindBind)
	if err != nil {
		t.Fatal(err)
	}
	if again != code {
		t.Fatalf("second open rotated the code %s -> %s", code, again)
	}
	for i := 0; i < 5; i++ {
		srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/start 000000", Chat: tgChat{ID: 200, Type: "private"}}})
	}
	if !strings.Contains(cap.joined(), "不要再点开始") {
		t.Fatalf("mismatch hint %s", cap.joined())
	}
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/start " + code, Chat: tgChat{ID: 200, Type: "private"}}})
	if _, ok := srv.tgBoundUser(200); !ok {
		t.Fatal("stale start payload destroyed the live code")
	}

	code, _, err = srv.issueTGCode(alice.ID, db.TGKindBind)
	if err != nil {
		t.Fatal(err)
	}
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/bind " + code, Chat: tgChat{ID: 200, Type: "private"}}})
	if _, ok := srv.tgBoundUser(200); !ok {
		t.Fatal("bind failed")
	}
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/me", Chat: tgChat{ID: 300, Type: "private"}}})
	me := cap.texts()
	if me[len(me)-1] != "还没有绑定" {
		t.Fatalf("foreign /me %q", me[len(me)-1])
	}

	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/sub", Chat: tgChat{ID: 200, Type: "private"}}})
	if strings.Contains(cap.joined(), "/api/sub/") {
		t.Fatalf("link shown before button %s", cap.joined())
	}
	srv.tgHandleUpdate(tgUpdate{Callback: &tgCallback{
		ID:   "cb1",
		Data: "sub",
		Message: &tgMessage{
			MessageID: 7,
			Chat:      tgChat{ID: 9, Type: "group"},
		},
	}})
	if strings.Contains(cap.joined(), "/api/sub/") {
		t.Fatalf("group callback revealed link %s", cap.joined())
	}
	srv.tgHandleUpdate(tgUpdate{Callback: &tgCallback{
		ID:   "cb2",
		Data: "sub",
		Message: &tgMessage{
			MessageID: 7,
			Chat:      tgChat{ID: 300, Type: "private"},
		},
	}})
	if strings.Contains(cap.joined(), "/api/sub/") {
		t.Fatalf("other chat revealed link %s", cap.joined())
	}
	srv.tgHandleUpdate(tgUpdate{Callback: &tgCallback{
		ID:   "cb3",
		Data: "sub",
		Message: &tgMessage{
			MessageID: 7,
			Chat:      tgChat{ID: 200, Type: "private"},
		},
	}})
	if !strings.Contains(cap.joined(), "https://panel.example/api/sub/") {
		t.Fatalf("own reveal %s", cap.joined())
	}

	n := strings.Count(cap.joined(), "离线")
	srv.tgScan()
	if strings.Count(cap.joined(), "tokyo 离线") != 1 {
		t.Fatalf("offline %s", cap.joined())
	}
	srv.tgScan()
	if strings.Count(cap.joined(), "tokyo 离线") != 1 {
		t.Fatalf("offline repeated %s", cap.joined())
	}
	srv.Hub.mu.Lock()
	srv.Hub.conns[row.ID] = &agentConn{closed: make(chan struct{})}
	srv.Hub.mu.Unlock()
	t.Cleanup(func() {
		srv.Hub.mu.Lock()
		delete(srv.Hub.conns, row.ID)
		srv.Hub.mu.Unlock()
	})
	srv.tgScan()
	if !strings.Contains(cap.joined(), "tokyo 已恢复在线") {
		t.Fatalf("recovery %s", cap.joined())
	}
	srv.tgScan()
	if strings.Count(cap.joined(), "已恢复在线") != 1 {
		t.Fatalf("recovery repeated %s", cap.joined())
	}
	_ = n

	if strings.Count(cap.joined(), "将于 2 天后到期") != 1 && strings.Count(cap.joined(), "将于 1 天后到期") != 1 && strings.Count(cap.joined(), "将于 3 天后到期") != 1 {
		// 48h can be 1 or 2 calendar days depending on the clock.
		if !strings.Contains(cap.joined(), "天后到期") {
			t.Fatalf("expire %s", cap.joined())
		}
	}
	expireN := strings.Count(cap.joined(), "天后到期") + strings.Count(cap.joined(), "今天到期")
	srv.tgScan()
	if strings.Count(cap.joined(), "天后到期")+strings.Count(cap.joined(), "今天到期") != expireN {
		t.Fatalf("expire repeated %s", cap.joined())
	}
	if !strings.Contains(cap.joined(), "流量已用 80%") {
		t.Fatalf("traffic %s", cap.joined())
	}

	jar, _ := cookiejar.New(nil)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)
	c := &http.Client{Jar: jar}
	login, _ := json.Marshal(map[string]string{"username": "admin", "password": "secret12"})
	res, err := c.Post(ts.URL+"/api/login", "application/json", bytesReader(login))
	if err != nil {
		t.Fatal(err)
	}
	decodeRes(t, res, nil)
	res, err = c.Get(ts.URL + "/api/settings")
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	decodeRes(t, res, &settings)
	raw, _ := json.Marshal(settings)
	if strings.Contains(string(raw), "TESTTOKEN") {
		t.Fatalf("token leaked %s", raw)
	}
	res, err = c.Post(ts.URL+"/api/settings/telegram/test", "application/json", bytesReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	decodeRes(t, res, nil)
	if !strings.Contains(cap.joined(), "liking 测试消息") {
		t.Fatalf("test message missing %s", cap.joined())
	}
	if !strings.Contains(fake.URL, "127.0.0.1") && !strings.Contains(fake.URL, "localhost") {
		t.Fatalf("fake url %s", fake.URL)
	}
}

func bytesReader(b []byte) *strings.Reader {
	return strings.NewReader(string(b))
}

func TestTelegramConnectAndToken(t *testing.T) {
	if got := normalizeTGToken("  bot123456:ABC"); got != "123456:ABC" {
		t.Fatalf("strip prefix %q", got)
	}
	if _, err := validateTGToken("https://api.telegram.org/bot123:ABC/getMe"); err == nil {
		t.Fatal("url token accepted")
	}
	if got := tgFriendly("Not Found"); !strings.Contains(got, "Bot Token") {
		t.Fatalf("friendly %q", got)
	}

	srv, cap, _ := newTGPanel(t)
	if err := db.SetSetting(srv.DB, "tg_admin_chat", ""); err != nil {
		t.Fatal(err)
	}
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/start", Chat: tgChat{ID: 300, Type: "private"}}})
	if !strings.Contains(cap.joined(), "用 Telegram 打开") || strings.Contains(cap.joined(), "生成绑定码") {
		t.Fatalf("help %s", cap.joined())
	}
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/status", Chat: tgChat{ID: 300, Type: "private"}}})
	if !strings.Contains(cap.joined(), "还不是管理员") {
		t.Fatalf("status deny %s", cap.joined())
	}

	admin, err := db.GetUserByName(srv.DB, "admin")
	if err != nil || admin == nil {
		t.Fatal(err)
	}
	code, _, err := srv.issueTGCode(admin.ID, db.TGKindAdmin)
	if err != nil {
		t.Fatal(err)
	}
	var stored int
	if err := srv.DB.QueryRow(`SELECT COUNT(*) FROM tg_codes WHERE code=?`, code).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("code not stored %d %v", stored, err)
	}
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: "/start " + code, Chat: tgChat{ID: 4242, Type: "private"}}})
	got, _ := db.GetSetting(srv.DB, "tg_admin_chat")
	if got != "4242" {
		t.Fatalf("admin chat %s", got)
	}
	if !strings.Contains(cap.joined(), "已连接") || !strings.Contains(cap.joined(), "/status") {
		t.Fatalf("claim reply %s", cap.joined())
	}

	alice, err := db.CreateUser(srv.DB, "bob", "x", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	code, _, err = srv.issueTGCode(alice.ID, db.TGKindBind)
	if err != nil {
		t.Fatal(err)
	}
	srv.tgHandleUpdate(tgUpdate{Message: &tgMessage{Text: code, Chat: tgChat{ID: 200, Type: "private"}}})
	if _, ok := srv.tgBoundUser(200); !ok {
		t.Fatal("bare digits did not bind")
	}

	if err := db.SetSetting(srv.DB, "tg_update_offset", "99"); err != nil {
		t.Fatal(err)
	}
	next := "999001:NEWTOKEN"
	if err := srv.saveTelegramSettings(nil, &next, nil, nil, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := db.GetSetting(srv.DB, "tg_bot_token")
	if raw != next {
		t.Fatalf("stored token %q", raw)
	}
	off, _ := db.GetSetting(srv.DB, "tg_update_offset")
	if off != "0" {
		t.Fatalf("offset %q", off)
	}
	prefixed := "bot888001:OTHER"
	if err := srv.saveTelegramSettings(nil, &prefixed, nil, nil, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ = db.GetSetting(srv.DB, "tg_bot_token")
	if raw != "888001:OTHER" {
		t.Fatalf("stripped token %q", raw)
	}
}

// S-01 (weekly scan 2026-12-21): code attempts are rate-limited
// per chat. After the window's attempts are spent, even the correct
// code is refused for that chat — and left unconsumed, so another
// chat (or the same chat later) can still use it.
func TestTGApplyCodeRateLimitPerChat(t *testing.T) {
	srv, cap, _ := newTGPanel(t)
	hash, err := HashPassword("bob12345")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := db.CreateUser(srv.DB, "bob", hash, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	const spammer = int64(555)
	for i := 0; i < 8; i++ {
		srv.tgApplyCode(spammer, "000000")
	}
	code, _, err := srv.issueTGCode(bob.ID, db.TGKindBind)
	if err != nil {
		t.Fatal(err)
	}
	// The spammer's 9th attempt inside the window is refused before
	// the code is even looked up.
	srv.tgApplyCode(spammer, code)
	if _, err := db.TGUserByChat(srv.DB, spammer); err == nil {
		t.Fatal("rate-limited chat bound successfully")
	}
	if !strings.Contains(cap.joined(), "尝试次数太多") {
		t.Fatalf("no rate-limit reply captured: %q", cap.joined())
	}
	// The code survived the refused attempt: another chat binds.
	srv.tgApplyCode(777, code)
	uid, err := db.TGUserByChat(srv.DB, 777)
	if err != nil || uid != bob.ID {
		t.Fatalf("other chat bind: uid=%d err=%v", uid, err)
	}
}

// S-01 (weekly scan 2026-12-21): the same wrong code resubmitted by
// the same chat — the stale /start payload fumble — counts once
// and can never void the live code, while distinct guesses from a
// chat do void it at the limit.
func TestTGStalePayloadCannotVoidLiveCode(t *testing.T) {
	srv, _, _ := newTGPanel(t)
	hash, err := HashPassword("carol123")
	if err != nil {
		t.Fatal(err)
	}
	carol, err := db.CreateUser(srv.DB, "carol", hash, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	code, _, err := srv.issueTGCode(carol.ID, db.TGKindBind)
	if err != nil {
		t.Fatal(err)
	}
	const chat = int64(4242)
	// Seven taps of the same stale payload: one counted guess.
	for i := 0; i < 7; i++ {
		srv.tgApplyCode(chat, "000000")
	}
	srv.tgApplyCode(chat, code)
	if _, err := db.TGUserByChat(srv.DB, chat); err != nil {
		t.Fatalf("live code destroyed by stale payload repeats: %v", err)
	}
}

func TestTGDistinctGuessesVoidCode(t *testing.T) {
	srv, _, _ := newTGPanel(t)
	hash, err := HashPassword("dave1234")
	if err != nil {
		t.Fatal(err)
	}
	dave, err := db.CreateUser(srv.DB, "dave", hash, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	code, _, err := srv.issueTGCode(dave.ID, db.TGKindBind)
	if err != nil {
		t.Fatal(err)
	}
	const chat = int64(4343)
	// Five DISTINCT wrong guesses void the outstanding code; the
	// correct code is then refused too.
	for _, g := range []string{"100001", "100002", "100003", "100004", "100005"} {
		if g == code {
			t.Fatal("guess collided with the issued code")
		}
		srv.tgApplyCode(chat, g)
	}
	srv.tgApplyCode(chat, code)
	if _, err := db.TGUserByChat(srv.DB, chat); err == nil {
		t.Fatal("voided code still bound")
	}
}
