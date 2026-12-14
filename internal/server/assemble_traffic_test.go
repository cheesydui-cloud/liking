package server

import (
	"testing"
	"time"

	"liking/internal/db"
	"liking/internal/wsproto"
)

// v0.11.0 #15 对拍: a sample arriving on a user-owned relay inbound is
// billed at the multiplier of its ENTRY inbound (chain-entry rule),
// not at the relay inbound's own (unset) multiplier. This test pins
// the behaviour of the hub billing assembly before/after it was
// extracted and shared with the WireGuard path.
func TestChainEntryMultiplierBilledViaEntry(t *testing.T) {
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
	entry, err := db.CreateInbound(d, &db.Inbound{
		ServerID: srv.ID, Name: "entry", Profile: "vless", Protocol: "vless",
		Network: "tcp", Security: "none", Core: "xray", Listen: "0.0.0.0",
		Port: 443, Enabled: true, Settings: "{}", LineKind: "direct",
	})
	if err != nil {
		t.Fatal(err)
	}
	u, err := db.CreateUser(d, "chainuser", "h", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	relay, err := db.CreateInbound(d, &db.Inbound{
		ServerID: srv.ID, Name: "relay", Profile: "vless", Protocol: "vless",
		Network: "tcp", Security: "none", Core: "xray", Listen: "0.0.0.0",
		Port: 8443, Enabled: true, Settings: "{}", LineKind: "chain",
		OwnerUserID: u.ID, EntryInboundID: entry.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := db.CreatePackage(d, "std", 0, 30, 0, "oneway")
	if err != nil {
		t.Fatal(err)
	}
	// Multiplier 2 lives on the ENTRY inbound only.
	if err := db.SetPackageInbounds(d, pkg.ID, []int64{entry.ID}, []float64{2}); err != nil {
		t.Fatal(err)
	}
	if err := db.BindUserPackage(d, u.ID, pkg.ID, time.Now().Add(30*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	email := db.EmailFor(u.ID, relay.ID)
	if err := db.UpsertClient(d, &db.Client{
		InboundID: relay.ID, UserID: u.ID, Email: email,
		UUID: "11111111-1111-1111-1111-111111111111", Username: "v", Password: "p", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	h := NewHub(d)
	st := wsproto.Stats{Samples: []wsproto.Sample{{Email: email, Up: 100, Down: 50}}}
	if err := h.applySamples(srv.ID, st.Samples, nil, ""); err != nil {
		t.Fatal(err)
	}
	fresh, err := db.GetUser(d, u.ID)
	if err != nil || fresh == nil {
		t.Fatalf("get user: %v", err)
	}
	if fresh.UsedUp != 200 || fresh.UsedDown != 100 {
		t.Fatalf("chain-entry multiplier not applied: used = %d/%d, want 200/100 (raw 100/50 x2 via entry)", fresh.UsedUp, fresh.UsedDown)
	}
}
