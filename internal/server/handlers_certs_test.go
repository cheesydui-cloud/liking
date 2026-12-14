package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liking/internal/certs"
	"liking/internal/db"
)

// Handler-level coverage for handlers_certs.go (report item 19). Only
// validation and storage paths are exercised: uploads are checked with
// locally self-signed pairs, and the ACME tests stop at the pre-flight
// validation inside issueACME (missing Cloudflare token, bad email,
// bad domain), so nothing here issues a real certificate or talks to
// an external ACME/Cloudflare endpoint.

type certFixture struct {
	ts    *httptest.Server
	d     *sql.DB
	admin *http.Client
	alice *http.Client
}

func newCertFixture(t *testing.T) *certFixture {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	mkUser := func(name, pw, role string) {
		t.Helper()
		hash, err := HashPassword(pw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.CreateUser(d, name, hash, role, ""); err != nil {
			t.Fatal(err)
		}
	}
	mkUser("admin", "secret12", "admin")
	mkUser("alice", "alice12", "user")
	srv, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	ts := httptest.NewServer(srv.Router())
	t.Cleanup(ts.Close)
	return &certFixture{
		ts:    ts,
		d:     d,
		admin: loginClient(t, ts.URL, "admin", "secret12"),
		alice: loginClient(t, ts.URL, "alice", "alice12"),
	}
}

func postStatus(t *testing.T, c *http.Client, url string, payload any) (int, []byte) {
	t.Helper()
	body, _ := json.Marshal(payload)
	res, err := c.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(res.Body); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, buf.Bytes()
}

type certView struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Domains   string `json:"domains"`
	Source    string `json:"source"`
	ExpiresAt int64  `json:"expires_at"`
	CertPEM   string `json:"cert_pem"`
	KeyPEM    string `json:"key_pem"`
}

func uploadCert(t *testing.T, f *certFixture, name, domains, certPEM, keyPEM string) certView {
	t.Helper()
	res, err := f.admin.Post(f.ts.URL+"/api/certs", "application/json", bytes.NewReader(certJSON(t, map[string]string{
		"name": name, "domains": domains, "cert_pem": certPEM, "key_pem": keyPEM,
	})))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Cert certView `json:"cert"`
	}
	decodeRes(t, res, &out)
	return out.Cert
}

func certJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCertsRequireAdmin(t *testing.T) {
	f := newCertFixture(t)
	anon := &http.Client{}
	if code, _ := getRaw(t, anon, f.ts.URL+"/api/certs"); code != http.StatusUnauthorized {
		t.Fatalf("anon GET /api/certs: %d, want 401", code)
	}
	if code, _ := getRaw(t, f.alice, f.ts.URL+"/api/certs"); code != http.StatusForbidden {
		t.Fatalf("user GET /api/certs: %d, want 403", code)
	}
	if code, _ := postStatus(t, f.alice, f.ts.URL+"/api/certs", map[string]string{"name": "x"}); code != http.StatusForbidden {
		t.Fatalf("user POST /api/certs: %d, want 403", code)
	}
	if code, _ := postStatus(t, f.alice, f.ts.URL+"/api/certs/selfsign", map[string]string{"domains": "a.example"}); code != http.StatusForbidden {
		t.Fatalf("user POST /api/certs/selfsign: %d, want 403", code)
	}
}

func TestCertUploadValidationAndRoundTrip(t *testing.T) {
	f := newCertFixture(t)

	// Not PEM at all.
	if code, body := postStatus(t, f.admin, f.ts.URL+"/api/certs", map[string]string{
		"name": "x", "cert_pem": "garbage", "key_pem": "garbage",
	}); code != http.StatusBadRequest {
		t.Fatalf("garbage upload: %d %s, want 400", code, body)
	}
	// A real key that does not match the certificate.
	certA, _, _, err := certs.SelfSign("a.example", []string{"a.example"})
	if err != nil {
		t.Fatal(err)
	}
	_, keyB, _, err := certs.SelfSign("b.example", []string{"b.example"})
	if err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM, _, err := certs.SelfSign("a.example", []string{"a.example"})
	if err != nil {
		t.Fatal(err)
	}
	_ = certA
	if code, body := postStatus(t, f.admin, f.ts.URL+"/api/certs", map[string]string{
		"name": "mismatch", "cert_pem": certPEM, "key_pem": keyB,
	}); code != http.StatusBadRequest {
		t.Fatalf("mismatched pair: %d %s, want 400", code, body)
	}

	// Valid pair, no explicit name/domains: both are derived from the
	// certificate itself.
	got := uploadCert(t, f, "", "", certPEM, keyPEM)
	if got.ID == 0 || got.Name != "a.example" || got.Source != "upload" {
		t.Fatalf("uploaded cert view: %+v", got)
	}
	if !strings.Contains(got.Domains, "a.example") || got.ExpiresAt <= 0 {
		t.Fatalf("uploaded cert meta: %+v", got)
	}
	// The API view must never carry PEM material...
	if got.CertPEM != "" || got.KeyPEM != "" {
		t.Fatalf("cert view leaks PEM: %+v", got)
	}
	// ...but the stored row keeps it.
	row, err := db.GetCert(f.d, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.CertPEM != certPEM || row.KeyPEM != keyPEM {
		t.Fatal("stored cert lost its PEM material")
	}

	// Get by id, list, and the error paths.
	res, err := f.admin.Get(f.ts.URL + "/api/certs/" + itoa(got.ID))
	if err != nil {
		t.Fatal(err)
	}
	var one struct {
		Cert certView `json:"cert"`
	}
	decodeRes(t, res, &one)
	if one.Cert.ID != got.ID || one.Cert.KeyPEM != "" {
		t.Fatalf("get cert: %+v", one.Cert)
	}
	res, err = f.admin.Get(f.ts.URL + "/api/certs")
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Certs []certView `json:"certs"`
	}
	decodeRes(t, res, &list)
	if len(list.Certs) != 1 || list.Certs[0].ID != got.ID {
		t.Fatalf("list certs: %+v", list.Certs)
	}
	if code, _ := getRaw(t, f.admin, f.ts.URL+"/api/certs/99999"); code != http.StatusNotFound {
		t.Fatalf("get missing cert: %d, want 404", code)
	}
	if code, _ := getRaw(t, f.admin, f.ts.URL+"/api/certs/abc"); code != http.StatusBadRequest {
		t.Fatalf("get cert with bad id: %d, want 400", code)
	}
}

func TestCertSelfSignHandler(t *testing.T) {
	f := newCertFixture(t)
	if code, body := postStatus(t, f.admin, f.ts.URL+"/api/certs/selfsign", map[string]string{}); code != http.StatusBadRequest {
		t.Fatalf("selfsign without name/domains: %d %s, want 400", code, body)
	}
	res, err := f.admin.Post(f.ts.URL+"/api/certs/selfsign", "application/json",
		bytes.NewReader(certJSON(t, map[string]string{"domains": "b.example, c.example"})))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Cert certView `json:"cert"`
	}
	decodeRes(t, res, &out)
	if out.Cert.Source != "selfsigned" || out.Cert.Name != "b.example" {
		t.Fatalf("selfsigned cert: %+v", out.Cert)
	}
	if !strings.Contains(out.Cert.Domains, "b.example") || !strings.Contains(out.Cert.Domains, "c.example") {
		t.Fatalf("selfsigned domains: %q", out.Cert.Domains)
	}
	if out.Cert.ExpiresAt <= 0 || out.Cert.KeyPEM != "" {
		t.Fatalf("selfsigned meta: %+v", out.Cert)
	}
}

func TestCertACMEPreflightValidation(t *testing.T) {
	f := newCertFixture(t)
	// No Cloudflare token saved: rejected before any network use.
	code, body := postStatus(t, f.admin, f.ts.URL+"/api/certs/acme", map[string]string{
		"domains": "x.example", "email": "a@b.example",
	})
	if code != http.StatusBadRequest || !strings.Contains(string(body), "Cloudflare") {
		t.Fatalf("acme without token: %d %s, want 400 mentioning Cloudflare", code, body)
	}
	// Token present but no usable email anywhere.
	if err := db.SetSetting(f.d, "cf_api_token", "fake-token-for-test"); err != nil {
		t.Fatal(err)
	}
	code, body = postStatus(t, f.admin, f.ts.URL+"/api/certs/acme", map[string]string{
		"domains": "x.example", "email": "not-an-email",
	})
	if code != http.StatusBadRequest || !strings.Contains(string(body), "邮箱") {
		t.Fatalf("acme with bad email: %d %s, want 400 mentioning email", code, body)
	}
	// Email fine, domain malformed: NormalizeDNS rejects it before
	// the ACME client is constructed.
	code, _ = postStatus(t, f.admin, f.ts.URL+"/api/certs/acme", map[string]string{
		"domains": "not a domain!!", "email": "a@b.example",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("acme with bad domain: %d, want 400", code)
	}
	// Nothing was stored by any of the rejected attempts.
	list, err := db.ListCerts(f.d)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("rejected acme attempts stored certs: %+v", list)
	}
}

func TestCertRenewRejectsNonACME(t *testing.T) {
	f := newCertFixture(t)
	certPEM, keyPEM, _, err := certs.SelfSign("r.example", []string{"r.example"})
	if err != nil {
		t.Fatal(err)
	}
	got := uploadCert(t, f, "", "", certPEM, keyPEM)
	code, body := postStatus(t, f.admin, f.ts.URL+"/api/certs/"+itoa(got.ID)+"/renew", map[string]string{})
	if code != http.StatusBadRequest || !strings.Contains(string(body), "Let's Encrypt") {
		t.Fatalf("renew uploaded cert: %d %s, want 400", code, body)
	}
	code, _ = postStatus(t, f.admin, f.ts.URL+"/api/certs/99999/renew", map[string]string{})
	if code != http.StatusNotFound {
		t.Fatalf("renew missing cert: %d, want 404", code)
	}
}

func TestCertDeleteInUseConflict(t *testing.T) {
	f := newCertFixture(t)
	certPEM, keyPEM, _, err := certs.SelfSign("d.example", []string{"d.example"})
	if err != nil {
		t.Fatal(err)
	}
	used := uploadCert(t, f, "", "", certPEM, keyPEM)
	free := uploadCert(t, f, "", "", certPEM, keyPEM)

	tok, err := db.RandomHex(8)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := db.CreateServer(f.d, "n1", "1.2.3.4", tok)
	if err != nil {
		t.Fatal(err)
	}
	certID := used.ID
	if _, err := db.CreateInbound(f.d, &db.Inbound{
		ServerID: srv.ID, Name: "with-cert", Profile: "vless-reality", Protocol: "vless",
		Network: "tcp", Security: "tls", Core: "xray", Listen: "0.0.0.0",
		Port: 443, Enabled: true, Settings: "{}", LineKind: "direct", CertID: &certID,
	}); err != nil {
		t.Fatal(err)
	}

	res := doJSON(t, f.admin, http.MethodDelete, f.ts.URL+"/api/certs/"+itoa(used.ID), nil)
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("delete in-use cert: %d, want 409", res.StatusCode)
	}
	res = doJSON(t, f.admin, http.MethodDelete, f.ts.URL+"/api/certs/"+itoa(free.ID), nil)
	decodeRes(t, res, nil)
	if code, _ := getRaw(t, f.admin, f.ts.URL+"/api/certs/"+itoa(free.ID)); code != http.StatusNotFound {
		t.Fatalf("deleted cert still readable: %d, want 404", code)
	}
}

func TestPublicCertStripsSecrets(t *testing.T) {
	if publicCert(nil) != nil {
		t.Fatal("publicCert(nil) must be nil")
	}
	in := &db.Certificate{ID: 7, Name: "n", CertPEM: "CERT", KeyPEM: "KEY", Domains: "a.example"}
	out := publicCert(in)
	if out.CertPEM != "" || out.KeyPEM != "" {
		t.Fatalf("publicCert kept PEM: %+v", out)
	}
	if out.ID != 7 || out.Name != "n" || out.Domains != "a.example" {
		t.Fatalf("publicCert lost fields: %+v", out)
	}
	if in.CertPEM != "CERT" || in.KeyPEM != "KEY" {
		t.Fatal("publicCert mutated its input")
	}
}

func TestNormalizePanelURLCertsHandler(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{"  https://panel.example  ", "https://panel.example", false},
		{"https://panel.example/", "https://panel.example", false},
		{"http://10.0.0.1:8899", "http://10.0.0.1:8899", false},
		{"ftp://panel.example", "", true},
		{"panel.example", "", true},
		{"https://panel.example/path", "", true},
		{"https://panel.example/?x=1", "", true},
		{"https://user@panel.example", "", true},
		{"https://panel example", "", true},
	}
	for _, c := range cases {
		got, err := normalizePanelURL(c.in)
		if c.wantErr {
			if err == nil {
				t.Fatalf("normalizePanelURL(%q) = %q, want error", c.in, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Fatalf("normalizePanelURL(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}
