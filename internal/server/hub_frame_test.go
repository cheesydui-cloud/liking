package server

import (
	"testing"

	"liking/internal/db"
	"liking/internal/wsproto"
)

// T-01 end to end at the hub: the same frame delivered twice (the
// first ack was lost after the batch landed) bills once; a frame
// without an ID keeps the historical at-least-once behaviour, and a
// new frame ID bills again.
func TestConsumeStatsDuplicateFrameBilledOnce(t *testing.T) {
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
	u, err := db.CreateUser(d, "framevictim", "h", "user", "")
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
	frame := wsproto.Stats{
		FrameID: "deadbeefdeadbeefdeadbeefdeadbeef",
		Samples: []wsproto.Sample{{Email: email, Up: 1000, Down: 500}},
	}
	if err := h.consumeStats(srv.ID, frame); err != nil {
		t.Fatal(err)
	}
	// Re-delivery of the identical frame (ack lost): success, no writes.
	if err := h.consumeStats(srv.ID, frame); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetUser(d, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.UsedUp != 1000 || got.UsedDown != 500 {
		t.Fatalf("used = %d/%d, want exactly 1000/500 after duplicate frame", got.UsedUp, got.UsedDown)
	}
	if n := h.TrafficWriteFailures(); n != 0 {
		t.Fatalf("duplicate frame counted as write failure: %d", n)
	}
	// A new frame ID is a new interval and bills again.
	frame.FrameID = "cafebabecafebabecafebabecafebabe"
	if err := h.consumeStats(srv.ID, frame); err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetUser(d, u.ID)
	if got.UsedUp != 2000 || got.UsedDown != 1000 {
		t.Fatalf("used = %d/%d, want 2000/1000 after a second frame", got.UsedUp, got.UsedDown)
	}
}
