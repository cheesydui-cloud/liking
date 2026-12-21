package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"liking/internal/corecfg"
	"liking/internal/db"
	"liking/internal/headscale"
)

// Tailscale phase 1 (v0.15.0), Headscale route — see
// work/Tailscale节点方案.md. This file is the control-plane service:
// settings, the Headscale client, the exit-key lifecycle, ACL policy
// management, and the background sync/enforcement loop. HTTP handlers
// live in handlers_tailscale.go, billing in tsacct.go.
//
// Standing rules carried over from the plan and the WG rework:
//   - Headscale trouble degrades Tailscale only. Every entry point
//     here fails soft (log + status), never blocks another protocol.
//   - An expired device cannot be revived; re-registration is the
//     product behaviour, and the portal says so.
//   - Nothing here ever guesses an owner for an unknown node.

const (
	tsSyncInterval   = time.Minute
	tsDesktopKeyLife = 7 * 24 * time.Hour
	tsExitKeyLife    = 365 * 24 * time.Hour
	tsExitKeyRenewIn = 30 * 24 * time.Hour
)

func tsEnabledSetting(d *sql.DB) bool {
	v, err := db.GetSetting(d, corecfg.SettingTSEnabled)
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

func tsDeviceLimit(d *sql.DB) int {
	n := db.SettingInt(d, corecfg.SettingTSDeviceLimit, 3)
	if n < 1 {
		n = 1
	}
	if n > 20 {
		n = 20
	}
	return n
}

func headscaleURL(d *sql.DB) string {
	v, _ := db.GetSetting(d, corecfg.SettingHeadscaleURL)
	return strings.TrimSpace(v)
}

func headscaleAPIKey(d *sql.DB) string {
	v, _ := db.GetSetting(d, corecfg.SettingHeadscaleAPIKey)
	return strings.TrimSpace(v)
}

func headscaleConfigured(d *sql.DB) bool {
	return headscaleURL(d) != "" && headscaleAPIKey(d) != ""
}

func hsClient(d *sql.DB) *headscale.Client {
	if !headscaleConfigured(d) {
		return nil
	}
	return headscale.New(headscaleURL(d), headscaleAPIKey(d))
}

// tsBareHost reduces a URL or host[:port] to a lowercase bare host
// for the exit-vs-Headscale same-machine comparison.
func tsBareHost(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		return strings.ToLower(h)
	}
	return strings.ToLower(s)
}

// headscaleHost exposes only the host of the configured control
// server for the settings page; the full URL is not a secret but the
// API key never leaves the server (same treatment as the kids URL).
func headscaleHost(d *sql.DB) string {
	raw := headscaleURL(d)
	if raw == "" {
		return ""
	}
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	if i := strings.IndexByte(raw, '/'); i >= 0 {
		raw = raw[:i]
	}
	return raw
}

// tsState is the last sync round's outcome, for the settings page and
// the admin status endpoint.
type tsState struct {
	mu       sync.Mutex
	OK       bool
	Error    string
	At       int64
	Nodes    int
	Users    int
	KeyExp   int64 // panel API key expiry (unix), 0 = unknown
	ExitWait int   // TS inbounds not yet joined/approved
}

func (s *Server) noteTSState(ok bool, errText string, nodes, users, exitWait int, keyExp int64) {
	st := &s.tsSync
	st.mu.Lock()
	defer st.mu.Unlock()
	st.OK = ok
	st.Error = errText
	st.At = time.Now().Unix()
	st.Nodes = nodes
	st.Users = users
	st.ExitWait = exitWait
	if keyExp > 0 {
		st.KeyExp = keyExp
	}
}

func (s *Server) tsStateJSON() map[string]any {
	st := &s.tsSync
	st.mu.Lock()
	defer st.mu.Unlock()
	return map[string]any{
		"configured":    headscaleConfigured(s.DB),
		"ok":            st.OK,
		"error":         st.Error,
		"at":            st.At,
		"nodes":         st.Nodes,
		"users":         st.Users,
		"exit_waiting":  st.ExitWait,
		"api_key_exp":   st.KeyExp,
		"device_limit":  tsDeviceLimit(s.DB),
		"enabled":       tsEnabledSetting(s.DB),
		"url_set":       headscaleURL(s.DB) != "",
		"api_key_set":   headscaleAPIKey(s.DB) != "",
		"control_host":  headscaleHost(s.DB),
	}
}

// ensureTSExitsUser returns the Headscale user that owns exit nodes,
// creating it on first use. The numeric id is cached in settings.
func (s *Server) ensureTSExitsUser(ctx context.Context, c *headscale.Client) (headscale.User, error) {
	if idStr, _ := db.GetSetting(s.DB, corecfg.SettingTSExitsUserID); strings.TrimSpace(idStr) != "" {
		users, err := c.ListUsers(ctx)
		if err == nil {
			for _, u := range users {
				if u.ID.String() == strings.TrimSpace(idStr) {
					return u, nil
				}
			}
		}
	}
	u, err := c.UserByName(ctx, corecfg.TSExitsUserName)
	if err != nil {
		return headscale.User{}, err
	}
	if u == nil {
		u, err = c.CreateUser(ctx, corecfg.TSExitsUserName)
		if err != nil {
			return headscale.User{}, err
		}
	}
	_ = db.SetSetting(s.DB, corecfg.SettingTSExitsUserID, u.ID.String())
	return *u, nil
}

// ensureTSExitKey makes sure a live reusable exit pre-auth key is
// stored for bundle builds. Rotation happens well before expiry; a
// logged-in exit never re-reads the key, so rotation is invisible.
func (s *Server) ensureTSExitKey(ctx context.Context, c *headscale.Client, exitsUser headscale.User) error {
	key, _ := db.GetSetting(s.DB, corecfg.SettingTSExitAuthKey)
	expStr, _ := db.GetSetting(s.DB, corecfg.SettingTSExitAuthKeyExp)
	exp, _ := strconv.ParseInt(strings.TrimSpace(expStr), 10, 64)
	if strings.TrimSpace(key) != "" && exp > time.Now().Add(tsExitKeyRenewIn).Unix() {
		return nil
	}
	pk, err := c.CreatePreAuthKey(ctx, exitsUser.ID, true, time.Now().Add(tsExitKeyLife))
	if err != nil {
		return err
	}
	expAt, perr := time.Parse(time.RFC3339, pk.Expiration)
	if perr != nil {
		expAt = time.Now().Add(tsExitKeyLife)
	}
	if err := db.SetSetting(s.DB, corecfg.SettingTSExitAuthKey, pk.Key); err != nil {
		return err
	}
	return db.SetSetting(s.DB, corecfg.SettingTSExitAuthKeyExp, strconv.FormatInt(expAt.Unix(), 10))
}

// ensureTSUser returns the panel user's Headscale identity, creating
// the Headscale user and the map row on first use.
func (s *Server) ensureTSUser(ctx context.Context, c *headscale.Client, userID int64) (*db.TSUser, error) {
	if row, err := db.GetTSUser(s.DB, userID); err == nil && row != nil && row.HSUserID > 0 {
		return row, nil
	}
	name := corecfg.TSHeadscaleUserName(userID)
	hu, err := c.UserByName(ctx, name)
	if err != nil {
		return nil, err
	}
	if hu == nil {
		hu, err = c.CreateUser(ctx, name)
		if err != nil {
			return nil, err
		}
	}
	row := &db.TSUser{UserID: userID, HSUserID: hu.ID.Int64(), HSName: name}
	if err := db.UpsertTSUser(s.DB, row); err != nil {
		return nil, err
	}
	return row, nil
}

// issueTSDesktopKey returns the user's current desktop pre-auth key,
// minting a fresh one when missing or close to expiry. Desktop CLIs
// consume it in one command; mobile apps cannot use it (no key field)
// and go through the auth-id approval instead.
func (s *Server) issueTSDesktopKey(ctx context.Context, c *headscale.Client, userID int64) (string, int64, error) {
	row, err := s.ensureTSUser(ctx, c, userID)
	if err != nil {
		return "", 0, err
	}
	if row.DesktopKey != "" && row.DesktopKeyExp > time.Now().Add(time.Hour).Unix() {
		return row.DesktopKey, row.DesktopKeyExp, nil
	}
	pk, err := c.CreatePreAuthKey(ctx, headscale.ID(strconv.FormatInt(row.HSUserID, 10)), true, time.Now().Add(tsDesktopKeyLife))
	if err != nil {
		return "", 0, err
	}
	expAt, perr := time.Parse(time.RFC3339, pk.Expiration)
	if perr != nil {
		expAt = time.Now().Add(tsDesktopKeyLife)
	}
	row.DesktopKey = pk.Key
	row.DesktopKeyExp = expAt.Unix()
	if err := db.UpsertTSUser(s.DB, row); err != nil {
		return "", 0, err
	}
	return pk.Key, expAt.Unix(), nil
}

// expireTSDesktopKey invalidates the user's stored desktop key, if
// any. Best effort: a key that Headscale already dropped is fine.
func (s *Server) expireTSDesktopKey(ctx context.Context, c *headscale.Client, row *db.TSUser) {
	if row == nil || row.DesktopKey == "" || row.HSUserID == 0 {
		return
	}
	_ = c.ExpirePreAuthKey(ctx, headscale.ID(strconv.FormatInt(row.HSUserID, 10)), row.DesktopKey)
	row.DesktopKey = ""
	row.DesktopKeyExp = 0
	_ = db.UpsertTSUser(s.DB, row)
}

// tsPolicyDoc renders the phase-1 ACL: panel users may use exit
// nodes (autogroup:internet) and nothing else — no user-to-user, no
// user-to-exit-host, no exit-initiated traffic. Default deny covers
// everything not listed.
func tsPolicyDoc(userNames []string) string {
	// The member list must serialize as [] when empty, never null:
	// Headscale's HuJSON parser rejects a null group value outright
	// (verified against a live 0.29.8). Members are user references
	// in the parser's grammar, which requires the trailing "@"
	// ("username must contain @") — also verified live.
	sorted := make([]string, 0, len(userNames))
	for _, n := range userNames {
		sorted = append(sorted, n+"@")
	}
	sort.Strings(sorted)
	doc := map[string]any{
		"groups": map[string]any{
			"group:ts-users": sorted,
		},
		"acls": []any{
			map[string]any{
				"action": "accept",
				"src":    []string{"group:ts-users"},
				"dst":    []string{"autogroup:internet:*"},
			},
		},
	}
	raw, _ := json.Marshal(doc)
	return string(raw)
}

func tsPolicyHash(doc string) string {
	sum := sha256.Sum256([]byte(doc))
	return hex.EncodeToString(sum[:])
}

// tsSyncLoop keeps Headscale and the panel in agreement: exit nodes
// joined + routes approved, device rows fresh, entitlements enforced,
// ACL policy current. It is the only writer of ts_devices besides the
// registration handlers, and it never touches another protocol.
func (s *Server) tsSyncLoop() {
	time.Sleep(15 * time.Second)
	ticker := time.NewTicker(tsSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.syncTailscaleOnce()
		}
	}
}

func (s *Server) syncTailscaleOnce() {
	// Serialize rounds: the ticker and the settings-save trigger can
	// otherwise interleave Headscale reads/writes (duplicate exit
	// pre-auth keys, ACL get/set races).
	s.tsSyncMu.Lock()
	defer s.tsSyncMu.Unlock()
	d := s.DB
	if d == nil || !headscaleConfigured(d) {
		return
	}
	c := hsClient(d)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	exitsUser, err := s.ensureTSExitsUser(ctx, c)
	if err != nil {
		s.noteTSState(false, "出口用户不可用: "+err.Error(), 0, 0, 0, 0)
		return
	}
	if err := s.ensureTSExitKey(ctx, c, exitsUser); err != nil {
		// The exits cannot (re)join without a key, but everything
		// already joined keeps working; record and continue.
		log.Printf("tailscale: exit key: %v", err)
	}
	nodes, err := c.ListNodes(ctx)
	if err != nil {
		s.noteTSState(false, "拉取设备列表失败: "+err.Error(), 0, 0, 0, 0)
		return
	}
	keyExp := int64(0)
	if keys, kerr := c.ListAPIKeys(ctx); kerr == nil {
		keyExp = tsOwnAPIKeyExpiry(keys, headscaleAPIKey(d))
	}

	// Index Headscale users for the device pass.
	hsUsers, _ := c.ListUsers(ctx)
	userNameByID := map[string]string{}
	for _, u := range hsUsers {
		userNameByID[u.ID.String()] = u.Name
	}

	exitWait := s.syncTSExits(ctx, c, nodes, exitsUser)
	s.syncTSDevices(ctx, c, nodes, exitsUser)
	s.enforceTSEntitlements(ctx, c)
	s.ensureTSACL(ctx, c, hsUsers)
	s.noteTSState(true, "", len(nodes), len(hsUsers), exitWait, keyExp)
}

// tsOwnAPIKeyExpiry finds the expiry of the API key the panel itself
// uses (matched by prefix — Headscale only ever shows prefixes).
func tsOwnAPIKeyExpiry(keys []headscale.APIKey, own string) int64 {
	own = strings.TrimSpace(own)
	if own == "" {
		return 0
	}
	for _, k := range keys {
		// Headscale masks the listed prefix ("hskey-api-XXXX-***"):
		// strip the mask decoration before comparing, or the panel's
		// own key never matches (verified against a live 0.29.8).
		p := strings.TrimRight(k.Prefix, "*")
		p = strings.TrimRight(p, "-")
		if p != "" && strings.HasPrefix(own, p) {
			if t, err := time.Parse(time.RFC3339, k.Expiration); err == nil {
				return t.Unix()
			}
		}
	}
	return 0
}

// syncTSExits matches exit nodes in Headscale to TS inbounds, stores
// their control-side identity into the inbound settings, and approves
// the exit route. Returns how many TS inbounds are still waiting.
func (s *Server) syncTSExits(ctx context.Context, c *headscale.Client, nodes []headscale.Node, exitsUser headscale.User) int {
	d := s.DB
	inbounds, err := db.ListInbounds(d)
	if err != nil {
		return 0
	}
	byHost := map[string]*headscale.Node{}
	for i := range nodes {
		n := &nodes[i]
		if n.User.ID.String() != exitsUser.ID.String() {
			continue
		}
		byHost[n.GivenName] = n
		if n.Name != "" {
			byHost[n.Name] = n
		}
	}
	waiting := 0
	for _, in := range inbounds {
		if in == nil || in.Profile != corecfg.ProfileTailscale {
			continue
		}
		host := corecfg.TSHostnameFor(in)
		n := byHost[host]
		if n == nil {
			waiting++
			continue
		}
		st := corecfg.ParseSettings(in.Settings)
		ip := ""
		if len(n.IPAddresses) > 0 {
			ip = n.IPAddresses[0]
		}
		changed := st.String("hs_node_id") != n.ID.String() || st.String("tailnet_ip") != ip
		if changed {
			st["hs_node_id"] = n.ID.String()
			st["tailnet_ip"] = ip
			if raw, merr := st.Marshal(); merr == nil {
				in.Settings = raw
				_ = db.UpdateInbound(d, in)
			}
		}
		approved := false
		for _, r := range n.ApprovedRoutes {
			if r == "0.0.0.0/0" {
				approved = true
			}
		}
		if !approved {
			if err := c.ApproveRoutes(ctx, n.ID, []string{"0.0.0.0/0"}); err != nil {
				log.Printf("tailscale: approve routes for %s: %v", host, err)
				waiting++
			}
		}
	}
	return waiting
}

// syncTSDevices refreshes ts_devices from the Headscale node list.
// Nodes owned by the exits user or by names that are not panel users
// are not user devices and are skipped — never guessed at.
func (s *Server) syncTSDevices(ctx context.Context, c *headscale.Client, nodes []headscale.Node, exitsUser headscale.User) {
	d := s.DB
	seen := map[string]struct{}{}
	for i := range nodes {
		n := &nodes[i]
		if n.User.ID.String() == exitsUser.ID.String() {
			continue
		}
		uid := tsPanelUserID(n.User.Name)
		if uid <= 0 {
			continue
		}
		if _, err := db.GetTSUser(d, uid); err != nil {
			// A device appeared for a panel user with no map row
			// (registered while the panel was down): adopt the
			// identity so billing and enforcement can see it.
			row := &db.TSUser{UserID: uid, HSUserID: n.User.ID.Int64(), HSName: n.User.Name}
			_ = db.UpsertTSUser(d, row)
		}
		ip := ""
		if len(n.IPAddresses) > 0 {
			ip = n.IPAddresses[0]
		}
		lastSeen := int64(0)
		if t, err := time.Parse(time.RFC3339, n.LastSeen); err == nil {
			lastSeen = t.Unix()
		}
		regAt := lastSeen
		if t, err := time.Parse(time.RFC3339, n.CreatedAt); err == nil {
			regAt = t.Unix()
		}
		name := n.GivenName
		if name == "" {
			name = n.Name
		}
		dv := &db.TSDevice{
			UserID:       uid,
			HSNodeID:     n.ID.String(),
			NodeKey:      n.NodeKey,
			Name:         name,
			TailnetIP:    ip,
			Online:       n.Online,
			Expired:      n.Expired(),
			LastSeen:     lastSeen,
			RegisteredAt: regAt,
		}
		if err := db.UpsertTSDevice(d, dv); err != nil {
			log.Printf("tailscale: upsert device %s: %v", n.ID, err)
			continue
		}
		seen[n.ID.String()] = struct{}{}
	}
	// Devices deleted on the control side disappear from the map;
	// rows the panel expired stay (they are the user's history and
	// the re-register notice hangs off them) until the user deletes
	// them from the portal.
	rows, err := db.ListTSDevices(d)
	if err != nil {
		return
	}
	for _, row := range rows {
		if row.HSNodeID == "" {
			continue
		}
		if _, ok := seen[row.HSNodeID]; ok {
			continue
		}
		if row.Expired {
			continue
		}
		_ = db.DeleteTSDevice(d, row.ID)
	}
}

// tsPanelUserID parses the panel's Headscale user naming (u<id>).
func tsPanelUserID(hsName string) int64 {
	if !strings.HasPrefix(hsName, "u") {
		return 0
	}
	n, err := strconv.ParseInt(hsName[1:], 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// enforceTSEntitlements expires the devices (and unused desktop key)
// of users who no longer hold an enabled TS client, and trims users
// over the device limit. It runs after the device refresh, on fresh
// rows.
func (s *Server) enforceTSEntitlements(ctx context.Context, c *headscale.Client) {
	d := s.DB
	rows, err := db.ListTSUsers(d)
	if err != nil {
		return
	}
	limit := tsDeviceLimit(d)
	for _, row := range rows {
		devices, err := db.ListTSDevicesByUser(d, row.UserID)
		if err != nil {
			continue
		}
		var live []*db.TSDevice
		for _, dv := range devices {
			if !dv.Expired {
				live = append(live, dv)
			}
		}
		entitled, _ := db.UserHasTSAccess(d, row.UserID)
		if !entitled {
			if len(live) == 0 && row.DesktopKey == "" {
				continue
			}
			for _, dv := range live {
				s.expireTSDevice(ctx, c, dv)
			}
			s.expireTSDesktopKey(ctx, c, row)
			if len(live) > 0 {
				_ = db.SetTSUserNotice(d, row.UserID, "套餐已到期、停用或流量用完，设备已下线；续费后需要重新连接一次。")
			}
			continue
		}
		if len(live) > limit {
			// Devices are ordered by registration; the newest
			// excess goes, the user's oldest devices stay.
			excess := live[limit:]
			for _, dv := range excess {
				s.expireTSDevice(ctx, c, dv)
			}
			_ = db.SetTSUserNotice(d, row.UserID, fmt.Sprintf("设备数超过上限 %d 台，多出的设备已下线；删掉不用的设备后可再添加。", limit))
		}
	}
}

// expireTSDevice expires one device on the control side and mirrors
// the state locally. Best effort: the local flag is only set when the
// control side agreed (or the node is already gone).
func (s *Server) expireTSDevice(ctx context.Context, c *headscale.Client, dv *db.TSDevice) {
	if dv == nil || dv.HSNodeID == "" {
		return
	}
	if err := c.ExpireNode(ctx, headscale.ID(dv.HSNodeID)); err != nil {
		if he, ok := err.(*headscale.Error); !ok || he.Status != 404 {
			log.Printf("tailscale: expire node %s: %v", dv.HSNodeID, err)
			return
		}
	}
	dv.Expired = true
	dv.Online = false
	_ = db.UpdateTSDevice(s.DB, dv)
}

// ensureTSACL pushes the phase-1 ACL when the panel-user set has
// changed since the last successful push. The previous document is
// kept in settings before every replace, so a bad push can be rolled
// back by hand.
func (s *Server) ensureTSACL(ctx context.Context, c *headscale.Client, hsUsers []headscale.User) {
	d := s.DB
	var names []string
	for _, u := range hsUsers {
		if tsPanelUserID(u.Name) > 0 {
			names = append(names, u.Name)
		}
	}
	doc := tsPolicyDoc(names)
	hash := tsPolicyHash(doc)
	if cur, _ := db.GetSetting(d, corecfg.SettingTSPolicyHash); cur == hash {
		return
	}
	if prev, err := c.GetPolicy(ctx); err == nil && prev != "" {
		_ = db.SetSetting(d, corecfg.SettingTSPolicyBackup, prev)
	}
	if err := c.SetPolicy(ctx, doc); err != nil {
		log.Printf("tailscale: set ACL policy: %v", err)
		return
	}
	_ = db.SetSetting(d, corecfg.SettingTSPolicyHash, hash)
}
