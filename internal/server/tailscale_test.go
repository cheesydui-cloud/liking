package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"liking/internal/corecfg"
	"liking/internal/db"
	"liking/internal/headscale"
	"liking/internal/wsproto"
)

// fakeHeadscale is an in-memory Headscale 0.29 double for the sync /
// entitlement / accounting tests. It records the calls the panel
// makes so tests can assert on expiries, route approvals and policy
// writes.
type fakeHeadscale struct {
	mu          sync.Mutex
	users       []headscale.User
	nodes       []headscale.Node
	nextUID     int64
	nextNID     int64
	keySeq      int
	expired     []string
	expiredKeys []string
	deleted     []string
	approved    map[string][]string
	policy      string
	policySet   int
	authIDs     map[string]string // authId -> user name to register under
	// registerDelay widens the panel-side count-then-approve window
	// so the device-limit race test is deterministic.
	registerDelay time.Duration
}

func newFakeHeadscale(t *testing.T) (*fakeHeadscale, string) {
	t.Helper()
	f := &fakeHeadscale{nextUID: 1, nextNID: 1000, approved: map[string][]string{}, authIDs: map[string]string{}}
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/api/v1/user", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Method == http.MethodPost {
			var body struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			u := headscale.User{ID: headscale.ID(strconv.FormatInt(f.nextUID, 10)), Name: body.Name}
			f.nextUID++
			f.users = append(f.users, u)
			write(w, map[string]any{"user": u})
			return
		}
		write(w, map[string]any{"users": f.users})
	})
	mux.HandleFunc("/api/v1/preauthkey", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var body struct {
			User       string `json:"user"`
			Reusable   bool   `json:"reusable"`
			Expiration string `json:"expiration"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.keySeq++
		k := headscale.PreAuthKey{ID: headscale.ID(strconv.Itoa(f.keySeq)), User: headscale.User{ID: headscale.ID(body.User)},
			Key: fmt.Sprintf("tskey-auth-%d", f.keySeq), Reusable: body.Reusable, Expiration: body.Expiration}
		write(w, map[string]any{"preAuthKey": k})
	})
	mux.HandleFunc("/api/v1/preauthkey/expire", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			User string `json:"user"`
			Key  string `json:"key"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.expiredKeys = append(f.expiredKeys, body.Key)
		f.mu.Unlock()
		write(w, map[string]any{})
	})
	mux.HandleFunc("/api/v1/node", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		write(w, map[string]any{"nodes": f.nodes})
	})
	mux.HandleFunc("/api/v1/node/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/node/"), "/")
		id := parts[0]
		switch {
		case len(parts) == 2 && parts[1] == "expire":
			f.expired = append(f.expired, id)
			for i := range f.nodes {
				if f.nodes[i].ID.String() == id {
					f.nodes[i].Expiry = time.Now().UTC().Format(time.RFC3339)
				}
			}
		case len(parts) == 2 && parts[1] == "approve_routes":
			var body struct {
				Routes []string `json:"routes"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.approved[id] = body.Routes
		case len(parts) == 2 && parts[1] == "rename":
			var body struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for i := range f.nodes {
				if f.nodes[i].ID.String() == id {
					f.nodes[i].Name = body.Name
				}
			}
		case r.Method == http.MethodDelete:
			f.deleted = append(f.deleted, id)
			kept := f.nodes[:0]
			for _, n := range f.nodes {
				if n.ID.String() != id {
					kept = append(kept, n)
				}
			}
			f.nodes = kept
		}
		write(w, map[string]any{"node": headscale.Node{ID: headscale.ID(id)}})
	})
	mux.HandleFunc("/api/v1/auth/register", func(w http.ResponseWriter, r *http.Request) {
		if f.registerDelay > 0 {
			time.Sleep(f.registerDelay)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		var body struct {
			User   string `json:"user"`
			AuthID string `json:"authId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		name, ok := f.authIDs[body.AuthID]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"unknown auth id"}`))
			return
		}
		n := headscale.Node{ID: headscale.ID(strconv.FormatInt(f.nextNID, 10)), Name: "localhost", GivenName: "localhost",
			NodeKey: "nodekey:mob1", User: headscale.User{Name: name}, Online: true,
			IPAddresses: []string{"100.64.9.9"}, RegisterMethod: "authkey",
			LastSeen: time.Now().UTC().Format(time.RFC3339), CreatedAt: time.Now().UTC().Format(time.RFC3339)}
		f.nextNID++
		f.nodes = append(f.nodes, n)
		write(w, map[string]any{"node": n})
	})
	mux.HandleFunc("/api/v1/policy", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Method == http.MethodPut {
			var body struct {
				Policy string `json:"policy"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.policy = body.Policy
			f.policySet++
		}
		write(w, map[string]any{"policy": f.policy, "updatedAt": "2026-01-01T00:00:00Z"})
	})
	mux.HandleFunc("/api/v1/apikey", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"apiKeys": []headscale.APIKey{{ID: "1", Prefix: "testkey", Expiration: time.Now().Add(30 * 24 * time.Hour).UTC().Format(time.RFC3339)}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv.URL
}

// tsFixture wires a memory DB + fake Headscale + one exit server with
// one TS inbound + one entitled user.
type tsFixture struct {
	s     *Server
	hs    *fakeHeadscale
	srv   *db.Server
	in    *db.Inbound
	user  *db.User
	pkg   *db.Package
	hsURL string
}

func newTSFixture(t *testing.T) *tsFixture {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	hs, url := newFakeHeadscale(t)
	for _, kv := range [][2]string{
		{corecfg.SettingHeadscaleURL, url},
		{corecfg.SettingHeadscaleAPIKey, "testkey"},
		{corecfg.SettingTSEnabled, "1"},
	} {
		if err := db.SetSetting(d, kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{DB: d, Hub: NewHub(d)}
	tok, err := db.RandomHex(8)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := db.CreateServer(d, "exit1", "203.0.113.10", tok)
	if err != nil {
		t.Fatal(err)
	}
	in, err := db.CreateInbound(d, &db.Inbound{
		ServerID: srv.ID, Name: "ts-us", Profile: corecfg.ProfileTailscale,
		Protocol: "tailscale", Network: "udp", Security: "none", Core: "tailscale",
		Listen: "0.0.0.0", Port: corecfg.TSDefaultPort, Enabled: true,
		Settings: `{"hostname":"exit-a"}`, LineKind: "direct",
	})
	if err != nil {
		t.Fatal(err)
	}
	hash, err := HashPassword("alice12")
	if err != nil {
		t.Fatal(err)
	}
	u, err := db.CreateUser(d, "alice", hash, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := db.CreatePackage(d, "tspack", 0, 30, 1, "oneway")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetPackageInbounds(d, pkg.ID, []int64{in.ID}, []float64{1}); err != nil {
		t.Fatal(err)
	}
	if err := db.BindUserPackage(d, u.ID, pkg.ID, time.Now().Add(30*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	fresh, err := db.GetUser(d, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := corecfg.ProvisionUser(d, fresh); err != nil {
		t.Fatal(err)
	}
	return &tsFixture{s: s, hs: hs, srv: srv, in: in, user: u, pkg: pkg, hsURL: url}
}

// addExitNode registers the exit machine on the fake control side.
func (f *fakeHeadscale) addExitNode() headscale.Node {
	f.mu.Lock()
	defer f.mu.Unlock()
	// The exits user is the first user the panel creates on the fake
	// (ID 1); syncTSExits matches exit nodes by that user ID.
	n := headscale.Node{ID: headscale.ID(strconv.FormatInt(f.nextNID, 10)), Name: "exit-a", GivenName: "exit-a",
		User: headscale.User{ID: "1", Name: corecfg.TSExitsUserName}, NodeKey: "nodekey:exit",
		Online: true, IPAddresses: []string{"100.64.0.1"},
		RegisterMethod: "authkey"}
	f.nextNID++
	f.nodes = append(f.nodes, n)
	return n
}

func (f *fakeHeadscale) addDeviceNode(userName, name, nodeKey string, lastSeen time.Time) headscale.Node {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := headscale.Node{ID: headscale.ID(strconv.FormatInt(f.nextNID, 10)), Name: name, GivenName: name,
		User: headscale.User{Name: userName}, NodeKey: nodeKey,
		Online: true, IPAddresses: []string{"100.64.0.55"},
		LastSeen:  lastSeen.UTC().Format(time.RFC3339),
		CreatedAt: lastSeen.UTC().Format(time.RFC3339), RegisterMethod: "authkey"}
	f.nextNID++
	f.nodes = append(f.nodes, n)
	return n
}

func TestTSSyncExitJoinDevicesAndPolicy(t *testing.T) {
	f := newTSFixture(t)
	exit := f.hs.addExitNode()
	dev := f.hs.addDeviceNode(corecfg.TSHeadscaleUserName(f.user.ID), "phone", "nodekey:dev1", time.Now())
	f.s.syncTailscaleOnce()

	// Exit identity landed in the inbound settings.
	in, err := db.GetInbound(f.s.DB, f.in.ID)
	if err != nil {
		t.Fatal(err)
	}
	st := corecfg.Settings{}
	_ = json.Unmarshal([]byte(in.Settings), &st)
	if st.String("hs_node_id") != exit.ID.String() || st.String("tailnet_ip") != "100.64.0.1" {
		t.Fatalf("exit settings: %v", st)
	}
	// Exit routes approved.
	f.hs.mu.Lock()
	routes := f.hs.approved[exit.ID.String()]
	policySet := f.hs.policySet
	f.hs.mu.Unlock()
	if len(routes) == 0 {
		t.Fatal("exit routes were not approved")
	}
	// Policy installed exactly once, with the internet-only rule.
	if policySet != 1 {
		t.Fatalf("policy PUT count %d", policySet)
	}
	if !strings.Contains(f.hs.policy, "autogroup:internet") || !strings.Contains(f.hs.policy, "group:ts-users") {
		t.Fatalf("policy content: %s", f.hs.policy)
	}
	// Device synced + adopted into ts_users.
	devices, err := db.ListTSDevicesByUser(f.s.DB, f.user.ID)
	if err != nil || len(devices) != 1 {
		t.Fatalf("devices: %v %+v", err, devices)
	}
	if devices[0].HSNodeID != dev.ID.String() || !devices[0].Online || devices[0].TailnetIP != "100.64.0.55" {
		t.Fatalf("device row %+v", devices[0])
	}
	row, err := db.GetTSUser(f.s.DB, f.user.ID)
	if err != nil || row == nil || row.HSName != corecfg.TSHeadscaleUserName(f.user.ID) {
		t.Fatalf("ts_users row: %v %+v", err, row)
	}
	// Second sync: no duplicate policy write, exit key reused.
	f.s.syncTailscaleOnce()
	f.hs.mu.Lock()
	if f.hs.policySet != 1 {
		t.Fatalf("policy rewritten on second sync: %d", f.hs.policySet)
	}
	f.hs.mu.Unlock()
	// Exits user + key were provisioned into settings.
	if got, _ := db.GetSetting(f.s.DB, corecfg.SettingTSExitsUserID); got == "" {
		t.Fatal("exits user id not cached")
	}
	if got, _ := db.GetSetting(f.s.DB, corecfg.SettingTSExitAuthKey); got == "" {
		t.Fatal("exit auth key not stored")
	}
}

func TestTSEntitlementLossExpiresDevices(t *testing.T) {
	f := newTSFixture(t)
	f.hs.addExitNode()
	dev := f.hs.addDeviceNode(corecfg.TSHeadscaleUserName(f.user.ID), "phone", "nodekey:dev1", time.Now())
	f.s.syncTailscaleOnce()
	devices, _ := db.ListTSDevicesByUser(f.s.DB, f.user.ID)
	if len(devices) != 1 || devices[0].Expired {
		t.Fatalf("precondition devices %+v", devices)
	}
	// Entitlement goes away.
	if err := db.UnbindUserPackage(f.s.DB, f.user.ID); err != nil {
		t.Fatal(err)
	}
	fresh, _ := db.GetUser(f.s.DB, f.user.ID)
	if _, err := corecfg.ProvisionUser(f.s.DB, fresh); err != nil {
		t.Fatal(err)
	}
	f.s.syncTailscaleOnce()
	f.hs.mu.Lock()
	expired := append([]string(nil), f.hs.expired...)
	f.hs.mu.Unlock()
	found := false
	for _, id := range expired {
		if id == dev.ID.String() {
			found = true
		}
	}
	if !found {
		t.Fatalf("device not expired on entitlement loss: %v", expired)
	}
	row, _ := db.GetTSUser(f.s.DB, f.user.ID)
	if row == nil || row.Notice == "" {
		t.Fatalf("re-register notice missing: %+v", row)
	}
	devices, _ = db.ListTSDevicesByUser(f.s.DB, f.user.ID)
	if len(devices) != 1 || !devices[0].Expired {
		t.Fatalf("device row not marked expired: %+v", devices)
	}
}

func TestTSDeviceLimitTrimsNewest(t *testing.T) {
	f := newTSFixture(t)
	if err := db.SetSetting(f.s.DB, corecfg.SettingTSDeviceLimit, "3"); err != nil {
		t.Fatal(err)
	}
	f.hs.addExitNode()
	name := corecfg.TSHeadscaleUserName(f.user.ID)
	base := time.Now().Add(-time.Hour)
	var ids []string
	for i := 0; i < 4; i++ {
		n := f.hs.addDeviceNode(name, fmt.Sprintf("dev-%d", i), fmt.Sprintf("nodekey:d%d", i), base.Add(time.Duration(i)*time.Minute))
		ids = append(ids, n.ID.String())
	}
	f.s.syncTailscaleOnce()
	f.hs.mu.Lock()
	expired := append([]string(nil), f.hs.expired...)
	f.hs.mu.Unlock()
	if len(expired) != 1 || expired[0] != ids[3] {
		t.Fatalf("want only the newest (4th) device expired, got %v (ids %v)", expired, ids)
	}
	row, _ := db.GetTSUser(f.s.DB, f.user.ID)
	if row == nil || !strings.Contains(row.Notice, "上限") {
		t.Fatalf("limit notice: %+v", row)
	}
}

func TestTSAccountingAttributionAndReset(t *testing.T) {
	f := newTSFixture(t)
	// Device row + anchor client (ProvisionUser already made one).
	if err := db.UpsertTSDevice(f.s.DB, &db.TSDevice{
		UserID: f.user.ID, HSNodeID: "2001", NodeKey: "nodekey:dev1",
		Name: "phone", TailnetIP: "100.64.0.55", Online: true,
	}); err != nil {
		t.Fatal(err)
	}
	peers := func(rx, tx int64, extra ...wsproto.TSPeerStat) []wsproto.TSPeerStat {
		return append([]wsproto.TSPeerStat{{NodeID: "2001", PublicKey: "nodekey:dev1", Rx: rx, Tx: tx}}, extra...)
	}
	// First sight: baseline only, nothing billed.
	if err := f.s.Hub.applyTSPeers(f.srv.ID, peers(1000, 2000)); err != nil {
		t.Fatal(err)
	}
	u, _ := db.GetUser(f.s.DB, f.user.ID)
	if u.UsedUp != 0 || u.UsedDown != 0 {
		t.Fatalf("first sight billed %+v", u)
	}
	// Growth bills the delta (Rx=up, Tx=down).
	if err := f.s.Hub.applyTSPeers(f.srv.ID, peers(1500, 2600)); err != nil {
		t.Fatal(err)
	}
	u, _ = db.GetUser(f.s.DB, f.user.ID)
	if u.UsedUp != 500 || u.UsedDown != 600 {
		t.Fatalf("delta billed up=%d down=%d", u.UsedUp, u.UsedDown)
	}
	// Unknown peer: billed to nobody, counted as unmatched.
	unknown := wsproto.TSPeerStat{NodeID: "9999", PublicKey: "nodekey:ghost", Rx: 700, Tx: 800}
	if err := f.s.Hub.applyTSPeers(f.srv.ID, peers(1500, 2600, unknown)); err != nil {
		t.Fatal(err)
	}
	u, _ = db.GetUser(f.s.DB, f.user.ID)
	if u.UsedUp != 500 || u.UsedDown != 600 {
		t.Fatalf("unknown peer leaked into billing: up=%d down=%d", u.UsedUp, u.UsedDown)
	}
	if got := f.s.Hub.TSUnmatchedBytes(f.srv.ID); got != 1500 {
		t.Fatalf("unmatched = %d, want 1500", got)
	}
	// tailscaled restart: counters drop. First low frame bills 0,
	// the confirming frame bills growth since the first low reading.
	if err := f.s.Hub.applyTSPeers(f.srv.ID, peers(10, 20)); err != nil {
		t.Fatal(err)
	}
	u, _ = db.GetUser(f.s.DB, f.user.ID)
	if u.UsedUp != 500 || u.UsedDown != 600 {
		t.Fatalf("low frame billed: up=%d down=%d", u.UsedUp, u.UsedDown)
	}
	if err := f.s.Hub.applyTSPeers(f.srv.ID, peers(60, 120)); err != nil {
		t.Fatal(err)
	}
	u, _ = db.GetUser(f.s.DB, f.user.ID)
	if u.UsedUp != 550 || u.UsedDown != 700 {
		t.Fatalf("post-reset growth billed up=%d down=%d, want 550/700", u.UsedUp, u.UsedDown)
	}
}

// S-04 (weekly scan 2026-12-21): cursors persist, so a panel
// restart resumes billing from the last committed frame — downtime
// growth bills once, re-delivery bills nothing, and a pending
// counter-reset confirmation survives the restart too.
func TestTSAccountingSurvivesPanelRestart(t *testing.T) {
	f := newTSFixture(t)
	if err := db.UpsertTSDevice(f.s.DB, &db.TSDevice{
		UserID: f.user.ID, HSNodeID: "2001", NodeKey: "nodekey:dev1",
		Name: "phone", TailnetIP: "100.64.0.55", Online: true,
	}); err != nil {
		t.Fatal(err)
	}
	peers := func(rx, tx int64) []wsproto.TSPeerStat {
		return []wsproto.TSPeerStat{{NodeID: "2001", PublicKey: "nodekey:dev1", Rx: rx, Tx: tx}}
	}
	used := func() (int64, int64) {
		u, _ := db.GetUser(f.s.DB, f.user.ID)
		return u.UsedUp, u.UsedDown
	}
	// Process 1: baseline, then a billed delta.
	if err := f.s.Hub.applyTSPeers(f.srv.ID, peers(1000, 2000)); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Hub.applyTSPeers(f.srv.ID, peers(1500, 2600)); err != nil {
		t.Fatal(err)
	}
	if up, down := used(); up != 500 || down != 600 {
		t.Fatalf("pre-restart billed up=%d down=%d, want 500/600", up, down)
	}
	// Restart (new Hub, same DB). The device kept moving traffic
	// during the downtime: (1500,2600) -> (2500,4600). The first
	// frame after the restart must bill that whole delta — this is
	// the traffic the in-memory cursor used to drop.
	h2 := NewHub(f.s.DB)
	if err := h2.applyTSPeers(f.srv.ID, peers(2500, 4600)); err != nil {
		t.Fatal(err)
	}
	if up, down := used(); up != 1500 || down != 2600 {
		t.Fatalf("downtime delta billed up=%d down=%d, want 1500/2600", up, down)
	}
	// Re-delivering the identical frame (lost ack) bills nothing.
	if err := h2.applyTSPeers(f.srv.ID, peers(2500, 4600)); err != nil {
		t.Fatal(err)
	}
	if up, down := used(); up != 1500 || down != 2600 {
		t.Fatalf("re-delivery double-billed up=%d down=%d", up, down)
	}
	// Second restart: only the new growth bills.
	h3 := NewHub(f.s.DB)
	if err := h3.applyTSPeers(f.srv.ID, peers(2600, 4700)); err != nil {
		t.Fatal(err)
	}
	if up, down := used(); up != 1600 || down != 2700 {
		t.Fatalf("second restart billed up=%d down=%d, want 1600/2700", up, down)
	}
	// A counter drop seen just before a restart keeps its pending
	// reset state across it: the confirming frame on the new
	// process bills growth since the first low reading.
	if err := h3.applyTSPeers(f.srv.ID, peers(10, 20)); err != nil {
		t.Fatal(err)
	}
	if up, down := used(); up != 1600 || down != 2700 {
		t.Fatalf("low frame billed up=%d down=%d", up, down)
	}
	h4 := NewHub(f.s.DB)
	if err := h4.applyTSPeers(f.srv.ID, peers(60, 120)); err != nil {
		t.Fatal(err)
	}
	if up, down := used(); up != 1650 || down != 2800 {
		t.Fatalf("post-restart reset growth billed up=%d down=%d, want 1650/2800", up, down)
	}
}

func TestTSRegisterAuthIDFlow(t *testing.T) {
	f := newTSFixture(t)
	name := corecfg.TSHeadscaleUserName(f.user.ID)
	f.hs.authIDs["reg-code-1"] = name
	rec := httptest.NewRecorder()
	f.s.tsRegisterDevice(rec, f.user.ID, "reg-code-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("register: %d %s", rec.Code, rec.Body.String())
	}
	devices, err := db.ListTSDevicesByUser(f.s.DB, f.user.ID)
	if err != nil || len(devices) != 1 {
		t.Fatalf("devices after register: %v %+v", err, devices)
	}
	if devices[0].TailnetIP != "100.64.9.9" || devices[0].Expired {
		t.Fatalf("registered device %+v", devices[0])
	}
	rec = httptest.NewRecorder()
	f.s.tsRegisterDevice(rec, f.user.ID, "bogus")
	if rec.Code == http.StatusOK {
		t.Fatal("bogus auth id must fail")
	}
}

// Regression (Grok audit 2026-12-22): tsRegisterDevice counted live
// devices and only then approved on Headscale, with nothing
// serializing the two steps — concurrent registrations for the
// same user all saw "below the limit" and the device count could
// exceed tsDeviceLimit. The fake's register delay stretches the
// count-then-approve window so the race is deterministic: without
// the registration lock every goroutine below succeeds.
func TestTSRegisterDeviceConcurrentLimit(t *testing.T) {
	f := newTSFixture(t)
	if err := db.SetSetting(f.s.DB, corecfg.SettingTSDeviceLimit, "1"); err != nil {
		t.Fatal(err)
	}
	f.hs.registerDelay = 150 * time.Millisecond
	name := corecfg.TSHeadscaleUserName(f.user.ID)
	const n = 8
	for i := 0; i < n; i++ {
		f.hs.authIDs[fmt.Sprintf("race-code-%d", i)] = name
	}
	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			rec := httptest.NewRecorder()
			f.s.tsRegisterDevice(rec, f.user.ID, fmt.Sprintf("race-code-%d", i))
			codes[i] = rec.Code
		}(i)
	}
	close(start)
	wg.Wait()
	ok := 0
	for _, c := range codes {
		if c == http.StatusOK {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("exactly one registration may succeed at limit 1, got %d (codes %v)", ok, codes)
	}
	devices, err := db.ListTSDevicesByUser(f.s.DB, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	live := 0
	for _, dv := range devices {
		if !dv.Expired {
			live++
		}
	}
	if live != 1 {
		t.Fatalf("live devices must stay at the limit 1, got %d", live)
	}
}

// Regression (live 0.29.8 drill): the API-key list masks prefixes
// ("hskey-api-XXXX-***"); the panel's own-key expiry lookup must
// still match. And an empty ACL group must serialize as [], not
// null — HuJSON rejects null group values.
func TestTSOwnAPIKeyExpiryMaskedPrefix(t *testing.T) {
	keys := []headscale.APIKey{{ID: "1", Prefix: "hskey-api-2jbJDXdTNcEj-***",
		Expiration: time.Now().Add(90 * 24 * time.Hour).UTC().Format(time.RFC3339)}}
	own := "hskey-api-2jbJDXdTNcEj-PryGEMTo5Ox2RK6vkacOQ12ncooNCOBvZE0oY1APnR96ZLSebRkcSbF6h1qt3ZYI"
	if got := tsOwnAPIKeyExpiry(keys, own); got <= 0 {
		t.Fatal("masked prefix must match the panel's own key")
	}
	if got := tsOwnAPIKeyExpiry(keys, "hskey-api-zzzzzzzzzzzzzz-other"); got != 0 {
		t.Fatalf("foreign key must not match, got %d", got)
	}
}

func TestTSPolicyDocEmptyGroupIsArray(t *testing.T) {
	doc := tsPolicyDoc(nil)
	if !strings.Contains(doc, `"group:ts-users":[]`) {
		t.Fatalf("empty group must serialize as []: %s", doc)
	}
	// Members carry the "@" user-reference suffix the 0.29 policy
	// parser requires (live-verified).
	doc = tsPolicyDoc([]string{"u7", "u3"})
	if !strings.Contains(doc, `"group:ts-users":["u3@","u7@"]`) {
		t.Fatalf("members must be sorted with @ suffix: %s", doc)
	}
}

// S-08 (weekly scan 2026-12-21): the portal reset revokes the
// desktop key on Headscale and clears the local copy; re-issuing
// afterwards mints a NEW key; a user with no key gets a clear
// refusal instead of a fake success.
func TestTSResetDesktopKey(t *testing.T) {
	f := newTSFixture(t)
	call := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/me/tailscale/desktop-key/reset", nil)
		req = req.WithContext(withUser(req.Context(), f.user))
		rec := httptest.NewRecorder()
		f.s.handleMeTSResetDesktopKey(rec, req)
		return rec
	}
	// No key yet: refused, nothing to reset.
	if rec := call(); rec.Code != http.StatusBadRequest {
		t.Fatalf("reset without key: %d %s", rec.Code, rec.Body.String())
	}
	// Issue a key through the real path.
	c := hsClient(f.s.DB)
	key1, _, err := f.s.issueTSDesktopKey(context.Background(), c, f.user.ID)
	if err != nil || key1 == "" {
		t.Fatalf("issue: %v", err)
	}
	// Reset: Headscale is told to expire exactly that key, and the
	// local copy is cleared.
	if rec := call(); rec.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	f.hs.mu.Lock()
	expired := append([]string{}, f.hs.expiredKeys...)
	f.hs.mu.Unlock()
	if len(expired) != 1 || expired[0] != key1 {
		t.Fatalf("headscale expired keys = %v, want [%s]", expired, key1)
	}
	row, _ := db.GetTSUser(f.s.DB, f.user.ID)
	if row == nil || row.DesktopKey != "" || row.DesktopKeyExp != 0 {
		t.Fatalf("local key not cleared: %+v", row)
	}
	// The portal payload no longer reports a key.
	if p := f.s.tsPortalPayload(f.user); p["key_set"] != false {
		t.Fatalf("payload key_set = %v after reset", p["key_set"])
	}
	// Re-issuing mints a different key (the fake sequences keys).
	key2, _, err := f.s.issueTSDesktopKey(context.Background(), c, f.user.ID)
	if err != nil || key2 == "" || key2 == key1 {
		t.Fatalf("re-issue: key2=%q err=%v", key2, err)
	}
}

// S-04 restart drill on a real file DB: the panel process dies
// (DB closed, Hub discarded) and a fresh process reopens the same
// file. Known traffic before the restart plus known growth during
// the "downtime" must land as exactly their sum — no double count,
// no dropped downtime bytes. Counters are fed directly, so the
// expected sums are exact (no source-parsing deviation band).
func TestTSAccountingRestartDrillFileDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	peers := func(rx, tx int64) []wsproto.TSPeerStat {
		return []wsproto.TSPeerStat{{NodeID: "2001", PublicKey: "nodekey:dev1", Rx: rx, Tx: tx}}
	}

	// Process 1: provision, baseline, one billed delta, then die.
	d1, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := db.RandomHex(8)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := db.CreateServer(d1, "exit1", "203.0.113.10", tok)
	if err != nil {
		t.Fatal(err)
	}
	in, err := db.CreateInbound(d1, &db.Inbound{
		ServerID: srv.ID, Name: "ts-us", Profile: corecfg.ProfileTailscale,
		Protocol: "tailscale", Network: "udp", Security: "none", Core: "tailscale",
		Listen: "0.0.0.0", Port: corecfg.TSDefaultPort, Enabled: true,
		Settings: `{"hostname":"exit-a"}`, LineKind: "direct",
	})
	if err != nil {
		t.Fatal(err)
	}
	hash, err := HashPassword("alice12")
	if err != nil {
		t.Fatal(err)
	}
	u, err := db.CreateUser(d1, "alice", hash, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := db.CreatePackage(d1, "tspack", 0, 30, 1, "oneway")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetPackageInbounds(d1, pkg.ID, []int64{in.ID}, []float64{1}); err != nil {
		t.Fatal(err)
	}
	if err := db.BindUserPackage(d1, u.ID, pkg.ID, time.Now().Add(30*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	fresh, err := db.GetUser(d1, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := corecfg.ProvisionUser(d1, fresh); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertTSDevice(d1, &db.TSDevice{
		UserID: u.ID, HSNodeID: "2001", NodeKey: "nodekey:dev1",
		Name: "phone", TailnetIP: "100.64.0.55", Online: true,
	}); err != nil {
		t.Fatal(err)
	}
	h1 := NewHub(d1)
	if err := h1.applyTSPeers(srv.ID, peers(1000, 2000)); err != nil {
		t.Fatal(err)
	}
	if err := h1.applyTSPeers(srv.ID, peers(1500, 2600)); err != nil {
		t.Fatal(err)
	}
	if err := d1.Close(); err != nil {
		t.Fatal(err)
	}

	// Process 2: the device accrued (1000, 2000) more during the
	// downtime. First frame after reopening must bill exactly the
	// pre-restart delta plus the downtime growth: totals go from
	// (500, 600) to (1500, 2600).
	d2, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	h2 := NewHub(d2)
	if err := h2.applyTSPeers(srv.ID, peers(2500, 4600)); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetUser(d2, u.ID)
	if err != nil || got == nil {
		t.Fatalf("user: %v %v", got, err)
	}
	if got.UsedUp != 1500 || got.UsedDown != 2600 {
		t.Fatalf("after restart billed up=%d down=%d, want 1500/2600 (500+1000 / 600+2000)", got.UsedUp, got.UsedDown)
	}
	// Re-delivery of the same frame bills nothing.
	if err := h2.applyTSPeers(srv.ID, peers(2500, 4600)); err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetUser(d2, u.ID)
	if got.UsedUp != 1500 || got.UsedDown != 2600 {
		t.Fatalf("re-delivery double-billed up=%d down=%d", got.UsedUp, got.UsedDown)
	}
	if err := d2.Close(); err != nil {
		t.Fatal(err)
	}

	// Process 3: a second restart bills only fresh growth.
	d3, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d3.Close()
	h3 := NewHub(d3)
	if err := h3.applyTSPeers(srv.ID, peers(2600, 4700)); err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetUser(d3, u.ID)
	if got.UsedUp != 1600 || got.UsedDown != 2700 {
		t.Fatalf("second restart billed up=%d down=%d, want 1600/2700", got.UsedUp, got.UsedDown)
	}
}
