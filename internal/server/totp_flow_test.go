package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"liking/internal/db"
	"liking/internal/totp"
)

// wrongTOTPCode returns a 6-digit code that does not verify against secret
// in the current ±1 step window.
func wrongTOTPCode(secret string) string {
	for _, cand := range []string{"000000", "111111", "222222", "123456", "654321", "999999"} {
		if !totp.Verify(secret, cand) {
			return cand
		}
	}
	return "000000"
}

func postJSON(t *testing.T, c *http.Client, url string, body any) (int, []byte) {
	t.Helper()
	raw, _ := json.Marshal(body)
	res, err := c.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func errText(b []byte) string {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err == nil {
		if s, ok := m["error"].(string); ok {
			return s
		}
	}
	return string(b)
}

// TestTOTPBindFlowDirectQR covers the 2026-12-20 flow: begin needs only a
// session and hands out a pending (not-yet-active) secret; enable requires
// password AND code; a pending secret never gates login; refreshing begin
// invalidates the previous pending secret.
func TestTOTPBindFlowDirectQR(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	hash, err := HashPassword("alicepass1")
	if err != nil {
		t.Fatal(err)
	}
	alice, err := db.CreateUser(d, "alice", hash, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ts := httptest.NewServer(srv.Router())
	defer ts.Close()

	login := func(code string) (int, []byte, *http.Client) {
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		body := map[string]string{"username": "alice", "password": "alicepass1"}
		if code != "" {
			body["totp"] = code
		}
		st, b := postJSON(t, c, ts.URL+"/api/login", body)
		return st, b, c
	}

	st, _, aliceC := login("")
	if st != 200 {
		t.Fatalf("initial login %d", st)
	}

	begin := func() (string, string) {
		st, b := postJSON(t, aliceC, ts.URL+"/api/totp/begin", map[string]string{})
		if st != 200 {
			t.Fatalf("begin %d %s", st, b)
		}
		var out struct {
			Secret string `json:"secret"`
			URI    string `json:"uri"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		if out.Secret == "" || !strings.Contains(out.URI, "secret="+out.Secret) {
			t.Fatalf("begin output %+v", out)
		}
		return out.Secret, out.URI
	}

	// begin 免密：直接下发待确认密钥。
	secret1, _ := begin()
	fresh, err := db.GetUser(d, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.TOTPEnabled || fresh.TOTPSecret != secret1 {
		t.Fatalf("after begin enabled=%v secret=%q", fresh.TOTPEnabled, fresh.TOTPSecret)
	}

	// 待确认不生效：不带验证码照样能登录，不出现 need_totp。
	st, b, _ := login("")
	if st != 200 {
		t.Fatalf("login with pending secret %d %s", st, b)
	}

	// 再次 begin 刷新待确认密钥：旧码失效。
	secret2, _ := begin()
	if secret2 == secret1 {
		t.Fatal("begin should refresh the pending secret")
	}
	st, b = postJSON(t, aliceC, ts.URL+"/api/totp/enable", map[string]string{
		"password": "alicepass1", "code": totp.MustCode(secret1, time.Now()),
	})
	if st != 400 || !strings.Contains(errText(b), "验证码不对") {
		t.Fatalf("enable with stale secret code %d %s", st, b)
	}

	// enable 双验：密码错 → 明确报密码错，且状态不变。
	goodCode := totp.MustCode(secret2, time.Now())
	st, b = postJSON(t, aliceC, ts.URL+"/api/totp/enable", map[string]string{
		"password": "wrongpass", "code": goodCode,
	})
	if st != 400 || !strings.Contains(errText(b), "当前密码错误") {
		t.Fatalf("enable with wrong password %d %s", st, b)
	}
	// 码错 → 明确报码错，且状态不变。
	st, b = postJSON(t, aliceC, ts.URL+"/api/totp/enable", map[string]string{
		"password": "alicepass1", "code": wrongTOTPCode(secret2),
	})
	if st != 400 || !strings.Contains(errText(b), "验证码不对") {
		t.Fatalf("enable with wrong code %d %s", st, b)
	}
	fresh, _ = db.GetUser(d, alice.ID)
	if fresh.TOTPEnabled {
		t.Fatal("failed enable attempts must not enable totp")
	}
	// 失败后待确认密钥仍在、仍可继续绑定（不被失败尝试清掉）。
	if fresh.TOTPSecret != secret2 {
		t.Fatalf("pending secret changed by failed enable: %q", fresh.TOTPSecret)
	}

	// 密码 + 码都对 → 启用。
	st, b = postJSON(t, aliceC, ts.URL+"/api/totp/enable", map[string]string{
		"password": "alicepass1", "code": goodCode,
	})
	if st != 200 {
		t.Fatalf("enable %d %s", st, b)
	}
	fresh, _ = db.GetUser(d, alice.ID)
	if !fresh.TOTPEnabled || fresh.TOTPSecret != secret2 {
		t.Fatalf("after enable enabled=%v", fresh.TOTPEnabled)
	}

	// 已启用后 begin 拒绝下发新密钥。
	st, b = postJSON(t, aliceC, ts.URL+"/api/totp/begin", map[string]string{})
	if st != 400 {
		t.Fatalf("begin while enabled %d %s", st, b)
	}

	// 登录拦截：无码 401 need_totp，带码 200。
	st, b, _ = login("")
	if st != 401 || !strings.Contains(string(b), "need_totp") {
		t.Fatalf("login without code after enable %d %s", st, b)
	}
	st, _, aliceC2 := login(totp.MustCode(secret2, time.Now()))
	if st != 200 {
		t.Fatalf("login with code %d", st)
	}

	// 解绑走现口径（密码 + 码），解绑后登录不再要码。
	st, b = postJSON(t, aliceC2, ts.URL+"/api/totp/disable", map[string]string{
		"password": "alicepass1", "code": totp.MustCode(secret2, time.Now()),
	})
	if st != 200 {
		t.Fatalf("disable %d %s", st, b)
	}
	st, _, _ = login("")
	if st != 200 {
		t.Fatalf("login after disable %d", st)
	}
}
