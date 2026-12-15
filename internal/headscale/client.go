// Package headscale is the panel's only door to its self-hosted
// Headscale control server (pinned to the 0.29.x API, /api/v1).
// Every call goes through here so the announced 0.30 API break only
// ever touches one package (plan §1.1). The client is deliberately
// thin: REST + Bearer API key, short timeouts, no retries that could
// wedge a request path — callers (a background sync loop and explicit
// admin/user actions) decide what a failure means. A Headscale outage
// must only ever degrade Tailscale features, never the panel.
package headscale

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks to one Headscale instance.
type Client struct {
	Base string // e.g. https://ts.example.com (no trailing slash)
	Key  string
	HTTP *http.Client
}

func New(base, key string) *Client {
	return &Client{
		Base: strings.TrimRight(strings.TrimSpace(base), "/"),
		Key:  strings.TrimSpace(key),
		HTTP: &http.Client{Timeout: 12 * time.Second},
	}
}

func (c *Client) Configured() bool {
	return c != nil && c.Base != "" && c.Key != ""
}

// ID is a Headscale numeric id. The 0.29 REST layer encodes uint64
// ids as JSON strings (protobuf JSON mapping), but some builds emit
// numbers; accept both.
type ID string

func (i *ID) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" {
		s = ""
	}
	*i = ID(s)
	return nil
}

func (i ID) String() string { return string(i) }
func (i ID) Int64() int64 {
	n, _ := strconv.ParseInt(string(i), 10, 64)
	return n
}

type User struct {
	ID        ID     `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
}

type PreAuthKey struct {
	ID ID `json:"id"`
	// User is the owning user OBJECT in 0.29 responses (verified
	// against a live 0.29.8: a plain string fails to unmarshal).
	User       User   `json:"user"`
	Key        string `json:"key"`
	Reusable   bool   `json:"reusable"`
	Ephemeral  bool   `json:"ephemeral"`
	Used       bool   `json:"used"`
	Expiration string `json:"expiration"`
	CreatedAt  string `json:"createdAt"`
}

type Node struct {
	ID              ID       `json:"id"`
	NodeKey         string   `json:"nodeKey"`
	Name            string   `json:"name"`      // DNS-safe given name
	GivenName       string   `json:"givenName"` // name as claimed at registration
	User            User     `json:"user"`
	IPAddresses     []string `json:"ipAddresses"`
	Online          bool     `json:"online"`
	LastSeen        string   `json:"lastSeen"`
	Expiry          string   `json:"expiry"`
	CreatedAt       string   `json:"createdAt"`
	ApprovedRoutes  []string `json:"approvedRoutes"`
	AvailableRoutes []string `json:"availableRoutes"`
	RegisterMethod  string   `json:"registerMethod"`
}

// Expired reports whether the node's key expiry is set and in the
// past (Headscale returns the zero time "0001-01-01T00:00:00Z" for a
// live node).
func (n *Node) Expired() bool {
	if n == nil || n.Expiry == "" || strings.HasPrefix(n.Expiry, "0001-") {
		return false
	}
	t, err := time.Parse(time.RFC3339, n.Expiry)
	return err == nil && time.Now().After(t)
}

type APIKey struct {
	ID         ID     `json:"id"`
	Prefix     string `json:"prefix"`
	Expiration string `json:"expiration"`
	CreatedAt  string `json:"createdAt"`
	LastSeen   string `json:"lastSeen"`
}

type Error struct {
	Op     string
	Status int
	Body   string
}

func (e *Error) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("headscale %s: HTTP %d: %s", e.Op, e.Status, e.Body)
	}
	return fmt.Sprintf("headscale %s: HTTP %d", e.Op, e.Status)
}

func (c *Client) do(ctx context.Context, op, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+"/api/v1"+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 12 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("headscale %s: %w", op, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		// Headscale error bodies are small JSON; keep the message
		// readable and never echo the request (it may carry a key).
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Message != "" {
			msg = e.Message
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return &Error{Op: op, Status: resp.StatusCode, Body: msg}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("headscale %s: 解析响应失败: %w", op, err)
		}
	}
	return nil
}

// ListUsers returns every Headscale user.
func (c *Client) ListUsers(ctx context.Context) ([]User, error) {
	var out struct {
		Users []User `json:"users"`
	}
	if err := c.do(ctx, "列出用户", http.MethodGet, "/user", nil, &out); err != nil {
		return nil, err
	}
	return out.Users, nil
}

func (c *Client) UserByName(ctx context.Context, name string) (*User, error) {
	users, err := c.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	for i := range users {
		if users[i].Name == name {
			return &users[i], nil
		}
	}
	return nil, nil
}

// CreateUser creates a Headscale user (namespace) by name.
func (c *Client) CreateUser(ctx context.Context, name string) (*User, error) {
	var out struct {
		User User `json:"user"`
	}
	if err := c.do(ctx, "创建用户", http.MethodPost, "/user", map[string]any{"name": name}, &out); err != nil {
		return nil, err
	}
	return &out.User, nil
}

// CreatePreAuthKey issues a pre-auth key for a user. expiration is an
// absolute time; Headscale requires it in the future.
func (c *Client) CreatePreAuthKey(ctx context.Context, userID ID, reusable bool, expiration time.Time) (*PreAuthKey, error) {
	var out struct {
		Key PreAuthKey `json:"preAuthKey"`
	}
	body := map[string]any{
		"user":       userID.String(),
		"reusable":   reusable,
		"ephemeral":  false,
		"expiration": expiration.UTC().Format(time.RFC3339),
	}
	if err := c.do(ctx, "签发预授权密钥", http.MethodPost, "/preauthkey", body, &out); err != nil {
		return nil, err
	}
	return &out.Key, nil
}

// ExpirePreAuthKey invalidates one unused pre-auth key.
func (c *Client) ExpirePreAuthKey(ctx context.Context, userID ID, key string) error {
	body := map[string]any{"user": userID.String(), "key": key}
	return c.do(ctx, "作废预授权密钥", http.MethodPost, "/preauthkey/expire", body, nil)
}

// RegisterNode approves an interactive registration (the mobile /
// GUI flow: the app shows an auth-id, a human pastes it into the
// portal, the panel approves it for that user). Headscale 0.29's
// endpoint is /auth/register; the client falls back to the newer
// /auth/approve shape if a build answers 404, so a point release in
// the 0.29 line cannot strand the flow.
func (c *Client) RegisterNode(ctx context.Context, userName, authID string) (*Node, error) {
	var out struct {
		Node Node `json:"node"`
	}
	err := c.do(ctx, "批准注册", http.MethodPost, "/auth/register",
		map[string]any{"user": userName, "authId": authID}, &out)
	if err == nil {
		return &out.Node, nil
	}
	if he, ok := err.(*Error); ok && he.Status == http.StatusNotFound {
		err2 := c.do(ctx, "批准注册", http.MethodPost, "/auth/approve",
			map[string]any{"authId": authID}, &out)
		if err2 == nil {
			return &out.Node, nil
		}
		return nil, err2
	}
	return nil, err
}

// ListNodes returns every node in the tailnet.
func (c *Client) ListNodes(ctx context.Context) ([]Node, error) {
	var out struct {
		Nodes []Node `json:"nodes"`
	}
	if err := c.do(ctx, "列出设备", http.MethodGet, "/node", nil, &out); err != nil {
		return nil, err
	}
	return out.Nodes, nil
}

// ExpireNode disables a node immediately (key expiry). The device
// cannot be revived afterwards; the user re-registers.
func (c *Client) ExpireNode(ctx context.Context, nodeID ID) error {
	return c.do(ctx, "过期设备", http.MethodPost, "/node/"+nodeID.String()+"/expire", map[string]any{}, nil)
}

func (c *Client) DeleteNode(ctx context.Context, nodeID ID) error {
	return c.do(ctx, "删除设备", http.MethodDelete, "/node/"+nodeID.String(), nil, nil)
}

func (c *Client) RenameNode(ctx context.Context, nodeID ID, name string) error {
	return c.do(ctx, "设备改名", http.MethodPost, "/node/"+nodeID.String()+"/rename/"+url.PathEscape(name), map[string]any{}, nil)
}

// ApproveRoutes approves the given routes (for exits: 0.0.0.0/0,
// which Headscale couples with ::/0 — see plan §7-6).
func (c *Client) ApproveRoutes(ctx context.Context, nodeID ID, routes []string) error {
	return c.do(ctx, "批准路由", http.MethodPost, "/node/"+nodeID.String()+"/approve_routes",
		map[string]any{"routes": routes}, nil)
}

// GetPolicy returns the current ACL policy document (HuJSON text).
func (c *Client) GetPolicy(ctx context.Context) (string, error) {
	var out struct {
		Policy string `json:"policy"`
	}
	if err := c.do(ctx, "读取 ACL", http.MethodGet, "/policy", nil, &out); err != nil {
		return "", err
	}
	return out.Policy, nil
}

// SetPolicy replaces the whole ACL policy document.
func (c *Client) SetPolicy(ctx context.Context, policy string) error {
	return c.do(ctx, "写入 ACL", http.MethodPut, "/policy", map[string]any{"policy": policy}, nil)
}

// ListAPIKeys returns the control server's API keys (for the expiry
// display; keys default to a 90-day life).
func (c *Client) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	var out struct {
		Keys []APIKey `json:"apiKeys"`
	}
	if err := c.do(ctx, "列出 API 密钥", http.MethodGet, "/apikey", nil, &out); err != nil {
		return nil, err
	}
	return out.Keys, nil
}
