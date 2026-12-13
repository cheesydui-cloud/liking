package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"liking/internal/db"
	"liking/internal/wsproto"
)

// BUG-07: the agent WebSocket handshake rejects a cross-site Origin
// (browser CSWSH defence in depth), while same-origin browser
// handshakes and Origin-less agent/CLI connections are unaffected.
func TestServeWSOriginCheck(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	row, err := db.CreateServer(d, "jp", "1.2.3.4", "tokentokentoken")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ts := httptest.NewServer(s.Router())
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/v1/agents"

	dialHello := func(origin string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var opts *websocket.DialOptions
		if origin != "" {
			opts = &websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{origin}}}
		}
		ws, _, err := websocket.Dial(ctx, wsURL, opts)
		if err != nil {
			return err
		}
		defer ws.Close(websocket.StatusNormalClosure, "")
		hello, _ := json.Marshal(wsproto.Hello{Token: row.Token, AgentVersion: "0.8.1", OS: "linux", Arch: "amd64"})
		b, _ := json.Marshal(wsproto.Envelope{Type: wsproto.TypeHello, ID: "1", Payload: hello})
		if err := ws.Write(ctx, websocket.MessageText, b); err != nil {
			return err
		}
		_, _, err = ws.Read(ctx) // hello_ack
		return err
	}

	if err := dialHello("http://evil.example"); err == nil {
		t.Fatal("cross-site Origin handshake was accepted")
	}
	if err := dialHello(ts.URL); err != nil {
		t.Fatalf("same-origin handshake rejected: %v", err)
	}
	if err := dialHello(""); err != nil {
		t.Fatalf("Origin-less (agent) handshake rejected: %v", err)
	}
}

// BUG-02 + O-B8: consumeStats surfaces a persistence failure instead of
// swallowing it, and the failure is counted on the Hub.
func TestConsumeStatsReportsWriteFailure(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	tok, err := db.RandomHex(8)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := db.CreateServer(d, "entry", "1.1.1.1", tok)
	if err != nil {
		t.Fatal(err)
	}
	in, err := db.CreateInbound(d, &db.Inbound{
		ServerID: srv.ID, Name: "v", Profile: "vless", Protocol: "vless",
		Network: "tcp", Security: "none", Core: "xray", Listen: "0.0.0.0",
		Port: 443, Enabled: true, Settings: "{}", LineKind: "direct",
	})
	if err != nil {
		t.Fatal(err)
	}
	u, err := db.CreateUser(d, "victim", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	email := db.EmailFor(u.ID, in.ID)
	if err := db.UpsertClient(d, &db.Client{
		InboundID: in.ID, UserID: u.ID, Email: email,
		UUID: "11111111-1111-1111-1111-111111111111", Username: "v", Password: "p", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	h := NewHub(d)
	st := wsproto.Stats{Samples: []wsproto.Sample{{Email: email, Up: 100, Down: 50}}}

	// Force AddTrafficBatch to fail on its users UPDATE.
	if _, err := d.Exec(`CREATE TRIGGER fail_users_update BEFORE UPDATE ON users
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := h.consumeStats(srv.ID, st); err == nil {
		t.Fatal("consumeStats swallowed the write failure")
	}
	if got := h.TrafficWriteFailures(); got != 1 {
		t.Fatalf("TrafficWriteFailures = %d, want 1", got)
	}
	fresh, err := db.GetUser(d, u.ID)
	if err != nil || fresh == nil {
		t.Fatalf("get user: %v", err)
	}
	if fresh.UsedUp != 0 || fresh.UsedDown != 0 {
		t.Fatalf("failed batch was partially applied: %+v", fresh)
	}

	// With the failure gone, the same frame persists and reports nil —
	// this is the re-report the agent makes after a failure ack.
	if _, err := d.Exec(`DROP TRIGGER fail_users_update`); err != nil {
		t.Fatal(err)
	}
	if err := h.consumeStats(srv.ID, st); err != nil {
		t.Fatalf("consumeStats after recovery: %v", err)
	}
	fresh, _ = db.GetUser(d, u.ID)
	if fresh.UsedUp != 100 || fresh.UsedDown != 50 {
		t.Fatalf("re-report not applied exactly once: %+v", fresh)
	}
	if got := h.TrafficWriteFailures(); got != 1 {
		t.Fatalf("TrafficWriteFailures after recovery = %d, want still 1", got)
	}
}

// BUG-02 end to end: a stats frame with an envelope ID gets a stats_ack
// whose OK mirrors whether the batch persisted.
func TestStatsAckReflectsPersistence(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	row, err := db.CreateServer(d, "jp", "1.2.3.4", "tokentokentoken")
	if err != nil {
		t.Fatal(err)
	}
	in, err := db.CreateInbound(d, &db.Inbound{
		ServerID: row.ID, Name: "v", Profile: "vless", Protocol: "vless",
		Network: "tcp", Security: "none", Core: "xray", Listen: "0.0.0.0",
		Port: 443, Enabled: true, Settings: "{}", LineKind: "direct",
	})
	if err != nil {
		t.Fatal(err)
	}
	u, err := db.CreateUser(d, "acker", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	email := db.EmailFor(u.ID, in.ID)
	if err := db.UpsertClient(d, &db.Client{
		InboundID: in.ID, UserID: u.ID, Email: email,
		UUID: "11111111-1111-1111-1111-111111111111", Username: "v", Password: "p", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	// The user needs a package covering the server, or the connect
	// reconcile deletes the client as unprovisioned before stats flow.
	pkg, err := db.CreatePackage(d, "std", 0, 30, 0, "oneway")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetPackageServers(d, pkg.ID, []int64{row.ID}); err != nil {
		t.Fatal(err)
	}
	if err := db.BindUserPackage(d, u.ID, pkg.ID, time.Now().Add(30*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ts := httptest.NewServer(s.Router())
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/v1/agents"
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close(websocket.StatusNormalClosure, "")
	hello, _ := json.Marshal(wsproto.Hello{Token: row.Token, AgentVersion: "0.8.1", OS: "linux", Arch: "amd64"})
	b, _ := json.Marshal(wsproto.Envelope{Type: wsproto.TypeHello, ID: "h1", Payload: hello})
	if err := ws.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.Read(ctx); err != nil { // hello_ack
		t.Fatal(err)
	}

	sendStats := func(id string) wsproto.StatsAck {
		t.Helper()
		st, _ := json.Marshal(wsproto.Stats{Samples: []wsproto.Sample{{Email: email, Up: 10, Down: 5}}})
		frame, _ := json.Marshal(wsproto.Envelope{Type: wsproto.TypeStats, ID: id, Payload: st})
		if err := ws.Write(ctx, websocket.MessageText, frame); err != nil {
			t.Fatal(err)
		}
		for {
			_, raw, err := ws.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var env wsproto.Envelope
			if err := json.Unmarshal(raw, &env); err != nil {
				t.Fatal(err)
			}
			if env.Type != wsproto.TypeStatsAck {
				continue // e.g. a pong
			}
			if env.ID != id {
				t.Fatalf("ack id = %q, want %q", env.ID, id)
			}
			var ack wsproto.StatsAck
			if err := json.Unmarshal(env.Payload, &ack); err != nil {
				t.Fatal(err)
			}
			return ack
		}
	}

	if ack := sendStats("stats-1"); !ack.OK {
		t.Fatalf("ack for persisted batch = %+v, want OK", ack)
	}
	if _, err := d.Exec(`CREATE TRIGGER fail_users_update BEFORE UPDATE ON users
		BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	if ack := sendStats("stats-2"); ack.OK {
		t.Fatalf("ack for failed batch = %+v, want OK=false", ack)
	}
	if _, err := d.Exec(`DROP TRIGGER fail_users_update`); err != nil {
		t.Fatal(err)
	}
}
