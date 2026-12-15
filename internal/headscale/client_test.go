package headscale

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeHS is a minimal in-memory Headscale 0.29 API double. IDs are
// emitted as JSON strings for users and numbers for nodes, matching
// the real server's mixed encoding the client must tolerate.
type fakeHS struct {
	users   []User
	nodes   []Node
	nextUID int64
	nextNID int64
	keys    []PreAuthKey
	policy  string
	expired []string
	deleted []string
	renamed map[string]string
	routes  map[string][]string
}

func newFakeHS(t *testing.T) (*fakeHS, *Client) {
	t.Helper()
	f := &fakeHS{nextUID: 1, nextNID: 100, renamed: map[string]string{}, routes: map[string][]string{}}
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/api/v1/user", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			write(w, map[string]any{"users": f.users})
		case http.MethodPost:
			var body struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			u := User{ID: ID(strconv.FormatInt(f.nextUID, 10)), Name: body.Name}
			f.nextUID++
			f.users = append(f.users, u)
			write(w, map[string]any{"user": u})
		}
	})
	mux.HandleFunc("/api/v1/preauthkey", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			User       string `json:"user"`
			Reusable   bool   `json:"reusable"`
			Ephemeral  bool   `json:"ephemeral"`
			Expiration string `json:"expiration"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		k := PreAuthKey{ID: "7", User: User{ID: ID(body.User)}, Key: "tskey-auth-fake", Reusable: body.Reusable, Expiration: body.Expiration}
		f.keys = append(f.keys, k)
		write(w, map[string]any{"preAuthKey": k})
	})
	mux.HandleFunc("/api/v1/preauthkey/expire", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{})
	})
	mux.HandleFunc("/api/v1/node", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"nodes": f.nodes})
	})
	mux.HandleFunc("/api/v1/node/", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/node/"), "/")
		id := parts[0]
		switch {
		case len(parts) == 2 && parts[1] == "expire":
			f.expired = append(f.expired, id)
		case len(parts) == 3 && parts[1] == "rename":
			f.renamed[id] = parts[2]
		case len(parts) == 2 && parts[1] == "approve_routes":
			var body struct {
				Routes []string `json:"routes"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.routes[id] = body.Routes
		case r.Method == http.MethodDelete:
			f.deleted = append(f.deleted, id)
		}
		write(w, map[string]any{"node": Node{ID: ID(id)}})
	})
	mux.HandleFunc("/api/v1/auth/register", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			User   string `json:"user"`
			AuthID string `json:"authId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.AuthID != "good-id" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"unknown auth id"}`))
			return
		}
		n := Node{ID: ID(strconv.FormatInt(f.nextNID, 10)), Name: "phone", User: User{Name: body.User}, Online: true}
		f.nextNID++
		f.nodes = append(f.nodes, n)
		write(w, map[string]any{"node": n})
	})
	mux.HandleFunc("/api/v1/policy", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			var body struct {
				Policy string `json:"policy"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.policy = body.Policy
		}
		write(w, map[string]any{"policy": f.policy, "updatedAt": "2026-01-01T00:00:00Z"})
	})
	mux.HandleFunc("/api/v1/apikey", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"apiKeys": []APIKey{{ID: "1", Prefix: "hskey-api-ab", Expiration: time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, New(srv.URL, "test-api-key")
}

func TestClientUserAndKeyFlow(t *testing.T) {
	_, c := newFakeHS(t)
	ctx := context.Background()
	u, err := c.CreateUser(ctx, "u42")
	if err != nil {
		t.Fatal(err)
	}
	if u.Name != "u42" || u.ID.String() != "1" {
		t.Fatalf("user %+v", u)
	}
	got, err := c.UserByName(ctx, "u42")
	if err != nil || got == nil || got.ID != u.ID {
		t.Fatalf("UserByName: %v %+v", err, got)
	}
	miss, err := c.UserByName(ctx, "nope")
	if err != nil || miss != nil {
		t.Fatalf("UserByName miss: %v %+v", err, miss)
	}
	k, err := c.CreatePreAuthKey(ctx, u.ID, true, time.Now().Add(time.Hour))
	if err != nil || k.Key != "tskey-auth-fake" || !k.Reusable {
		t.Fatalf("key: %v %+v", err, k)
	}
}

func TestClientRegisterAndNodeOps(t *testing.T) {
	f, c := newFakeHS(t)
	ctx := context.Background()
	n, err := c.RegisterNode(ctx, "u42", "good-id")
	if err != nil {
		t.Fatal(err)
	}
	if n.ID.String() != "100" {
		t.Fatalf("node id %q", n.ID.String())
	}
	if _, err := c.RegisterNode(ctx, "u42", "bad-id"); err == nil {
		t.Fatal("bad auth id must error")
	} else if he, ok := err.(*Error); !ok || he.Status != 400 {
		t.Fatalf("error shape: %v", err)
	}
	if err := c.ExpireNode(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.RenameNode(ctx, n.ID, "my-phone"); err != nil {
		t.Fatal(err)
	}
	if err := c.ApproveRoutes(ctx, n.ID, []string{"0.0.0.0/0", "::/0"}); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteNode(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.expired) != 1 || f.renamed["100"] != "my-phone" || len(f.routes["100"]) != 2 || len(f.deleted) != 1 {
		t.Fatalf("recorded: expired=%v renamed=%v routes=%v deleted=%v", f.expired, f.renamed, f.routes, f.deleted)
	}
}

func TestClientPolicyAndAPIKeys(t *testing.T) {
	f, c := newFakeHS(t)
	ctx := context.Background()
	if err := c.SetPolicy(ctx, `{"acls":[]}`); err != nil {
		t.Fatal(err)
	}
	got, err := c.GetPolicy(ctx)
	if err != nil || got != f.policy {
		t.Fatalf("policy roundtrip: %v %q", err, got)
	}
	keys, err := c.ListAPIKeys(ctx)
	if err != nil || len(keys) != 1 || keys[0].Prefix != "hskey-api-ab" {
		t.Fatalf("apikeys: %v %+v", err, keys)
	}
}

func TestClientConfiguredFlag(t *testing.T) {
	if New("", "k").Configured() {
		t.Fatal("empty base must not be configured")
	}
	if New("https://hs.example.com", "").Configured() {
		t.Fatal("empty key must not be configured")
	}
	if !New("https://hs.example.com/", "k").Configured() {
		t.Fatal("base+key must be configured")
	}
	if got := New("https://hs.example.com/", "k").Base; got != "https://hs.example.com" {
		t.Fatalf("base not trimmed: %q", got)
	}
}
