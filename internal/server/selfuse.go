package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"liking/internal/corecfg"
	"liking/internal/db"
)

// Admin personal list ("管理员自用", v0.12.0). The admin's subscription
// page stops being an all-nodes dashboard: it lists only the nodes he
// pulled in from the node pool, and the list IS his subscription.
//
// Storage (settings keys, no schema change):
//   selfuse_mode.<uid>  = "1" once the admin switched to list mode
//   selfuse_list.<uid>  = JSON array of entry keys, in display order:
//                         "123"        a local inbound id
//                         "kids:<fp>"  an external kids node (see kids.go)
//
// Semantics while mode is on (admin accounts only; regular users keep
// the starred semantics untouched):
//   - subscription content = list entries that are currently available
//   - empty list = empty subscription (the old "empty starred = all in"
//     reversal is gone for the admin's own subscription)
//   - an unavailable entry stays in the list with its reason shown and
//     re-enters the subscription automatically when it recovers
//
// Availability of a local entry mirrors generation exactly: enabled
// client for the admin + inboundLive (enabled / not over quota / core
// present) + its server online. An offline server's nodes are
// "实例离线 · 暂时不进订阅" in list mode (the v4 design's rule); the
// legacy starred path does not apply that extra filter.

func selfuseModeKey(userID int64) string {
	return "selfuse_mode." + strconv.FormatInt(userID, 10)
}

func selfuseListKey(userID int64) string {
	return "selfuse_list." + strconv.FormatInt(userID, 10)
}

func selfuseModeOn(d *sql.DB, userID int64) bool {
	v, _ := db.GetSetting(d, selfuseModeKey(userID))
	return strings.TrimSpace(v) == "1"
}

func selfuseEntryLocal(id int64) string {
	return strconv.FormatInt(id, 10)
}

func selfuseEntryKids(fp string) string {
	return "kids:" + fp
}

func parseSelfuseEntry(key string) (localID int64, kidsFP string, ok bool) {
	key = strings.TrimSpace(key)
	if strings.HasPrefix(key, "kids:") {
		fp := strings.TrimSpace(strings.TrimPrefix(key, "kids:"))
		if fp != "" {
			return 0, fp, true
		}
		return 0, "", false
	}
	id, err := strconv.ParseInt(key, 10, 64)
	if err != nil || id <= 0 {
		return 0, "", false
	}
	return id, "", true
}

func loadSelfuseList(d *sql.DB, userID int64) []string {
	raw, _ := db.GetSetting(d, selfuseListKey(userID))
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}
	var keys []string
	if err := json.Unmarshal([]byte(raw), &keys); err != nil {
		return []string{}
	}
	out := make([]string, 0, len(keys))
	seen := map[string]struct{}{}
	for _, k := range keys {
		if _, _, ok := parseSelfuseEntry(k); !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}

func saveSelfuseList(d *sql.DB, userID int64, keys []string) error {
	if keys == nil {
		keys = []string{}
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	return db.SetSetting(d, selfuseListKey(userID), string(raw))
}

func selfuseLocalIDs(d *sql.DB, userID int64) []int64 {
	var out []int64
	for _, k := range loadSelfuseList(d, userID) {
		if id, _, ok := parseSelfuseEntry(k); ok && id > 0 {
			out = append(out, id)
		}
	}
	return out
}

func selfuseKidsFPs(d *sql.DB, userID int64) []string {
	var out []string
	for _, k := range loadSelfuseList(d, userID) {
		if _, fp, ok := parseSelfuseEntry(k); ok && fp != "" {
			out = append(out, fp)
		}
	}
	return out
}

// currentSubInboundIDs returns the inbound ids that make up the admin's
// subscription under the pre-list-mode rules, in subscription order.
// It runs the real pipeline (clients → legacy starred filter →
// collectSubItems) so the migration import matches the generated
// subscription one-for-one.
func currentSubInboundIDs(d *sql.DB, u *db.User, over map[int64]bool) ([]int64, error) {
	clients, err := db.ListClientsByUser(d, u.ID)
	if err != nil {
		return nil, err
	}
	clients = filterStarredClientsLegacy(d, u, clients)
	items, err := collectSubItems(d, u, clients, over)
	if err != nil {
		return nil, err
	}
	out := []int64{}
	seen := map[int64]struct{}{}
	for _, it := range items {
		if it.in == nil {
			continue
		}
		if _, dup := seen[it.in.ID]; dup {
			continue
		}
		seen[it.in.ID] = struct{}{}
		out = append(out, it.in.ID)
	}
	return out, nil
}

// filterStarredClientsLegacy is the pre-v0.12.0 admin filter: empty
// starred set = everything in, non-empty = only starred in. Regular
// users never reach it (the function no-ops for them), and the admin
// keeps it until he switches to personal-list mode.
func filterStarredClientsLegacy(d *sql.DB, u *db.User, clients []*db.Client) []*db.Client {
	if u == nil || u.Role != "admin" || len(clients) == 0 {
		return clients
	}
	ids := loadStarredIDs(d, u.ID)
	if len(ids) == 0 {
		return clients
	}
	allow := map[int64]struct{}{}
	for _, id := range ids {
		allow[id] = struct{}{}
	}
	out := make([]*db.Client, 0, len(ids))
	for _, c := range clients {
		if c == nil {
			continue
		}
		if _, ok := allow[c.InboundID]; ok {
			out = append(out, c)
		}
	}
	return out
}

// filterClientsSelfuse applies personal-list mode: only listed local
// inbounds stay, and nodes on offline servers pause out of the
// subscription while the server is down.
func filterClientsSelfuse(d *sql.DB, u *db.User, clients []*db.Client) []*db.Client {
	allow := map[int64]struct{}{}
	for _, id := range selfuseLocalIDs(d, u.ID) {
		allow[id] = struct{}{}
	}
	out := make([]*db.Client, 0, len(clients))
	for _, c := range clients {
		if c == nil {
			continue
		}
		if _, ok := allow[c.InboundID]; !ok {
			continue
		}
		in, err := db.GetInbound(d, c.InboundID)
		if err != nil || in == nil {
			continue
		}
		if in.ServerOnline == 0 {
			continue
		}
		out = append(out, c)
	}
	return out
}

// extSubNode is one available external (kids) node taking part in the
// admin's generated subscription, with its display name already
// resolved through the same naming rule as local nodes.
type extSubNode struct {
	FP   string
	Name string
	URI  string
}

// selfuseExtSubNodes returns the available kids entries of the admin's
// list, in list order. Delisted entries are not available and stay out.
func selfuseExtSubNodes(d *sql.DB, u *db.User, localCount int) []extSubNode {
	if u == nil || u.Role != "admin" || !selfuseModeOn(d, u.ID) {
		return nil
	}
	snap := loadKidsSnapshot(d)
	fps := selfuseKidsFPs(d, u.ID)
	if len(fps) == 0 {
		return nil
	}
	multi := localCount+len(fps) > 1
	var out []extSubNode
	used := map[string]struct{}{}
	for _, fp := range fps {
		n, ok := snap.nodeByFP(fp)
		if !ok {
			continue
		}
		name := uniqueSubName(subDisplayName(u.Username, n.Name, multi), used)
		out = append(out, extSubNode{FP: fp, Name: name, URI: n.URI})
	}
	return out
}

// --- availability / row building -------------------------------------

type selfuseLocalInfo struct {
	In      *db.Inbound
	Avail   bool
	Reason  string // why it is not entering the subscription ("" when Avail)
	HasSub  bool   // avail + enabled client: actually in the subscription
	State   string // probe display state: ok | down | none
	Latency int64
	ProbeTS int64
	Note    string // UDP 不自动测 / 手动测
}

// localSelfuseInfo evaluates one local inbound for the self-use page.
// over is the server-over-quota map; states the latest node probe map.
func (s *Server) localSelfuseInfo(in *db.Inbound, u *db.User, over map[int64]bool, states map[int64]db.NodeState) selfuseLocalInfo {
	info := selfuseLocalInfo{In: in, State: "none"}
	if in == nil {
		info.Reason = "节点不存在"
		return info
	}
	reason := inboundSkipReason(s.DB, in, over)
	switch {
	case reason == "skip":
		info.Reason = "skip"
		return info
	case reason != "":
		info.Reason = reason
	case in.ServerOnline == 0:
		info.Reason = "实例离线"
	default:
		info.Avail = true
	}
	if in.Profile == corecfg.ProfileTailscale {
		// Tailscale nodes never enter a subscription (no format can
		// carry them); the pool lists the row with its reason instead
		// of pretending it can be checked in. The admin connects from
		// the portal Tailscale card like any other user.
		info.Avail = false
		info.HasSub = false
		info.Reason = "Tailscale 节点不进订阅，在门户的 Tailscale 卡片里连接"
		info.Note = "状态同步"
		return info
	}
	if info.Avail {
		if cl, err := db.GetClient(s.DB, in.ID, u.ID); err == nil && cl != nil && cl.Enabled {
			info.HasSub = true
		} else {
			info.Reason = "未生成客户端"
			info.Avail = false
		}
	}
	// Probe display state (never affects availability).
	if in.Profile == corecfg.ProfileWireGuard {
		info.Note = "手动测"
	} else if inboundReachProto(in) == "udp" {
		info.Note = "UDP 不自动测"
	} else if st, ok := states[in.ID]; ok {
		info.ProbeTS = st.TS
		if st.OK {
			info.State = "ok"
			info.Latency = st.LatencyMS
		} else {
			info.State = "down"
		}
	}
	return info
}

func (s *Server) nodeStateMap() map[int64]db.NodeState {
	out := map[int64]db.NodeState{}
	states, err := db.LatestNodeStates(s.DB)
	if err != nil {
		return out
	}
	for _, st := range states {
		out[st.TargetID] = st
	}
	return out
}

func localRowJSON(d *sql.DB, info selfuseLocalInfo, u *db.User, inList bool) map[string]any {
	in := info.In
	row := map[string]any{
		"key":         selfuseEntryLocal(in.ID),
		"kind":        "local",
		"id":          in.ID,
		"name":        in.Name,
		"server_id":   in.ServerID,
		"server_name": in.ServerName,
		"profile":     in.Profile,
		"line_kind":   in.LineKind,
		"host":        corecfg.ShareHost(in),
		"port":        in.Port,
		"owned":       in.OwnerUserID != 0,
		"available":   info.HasSub,
		"reason":      "",
		"in_list":     inList,
		"state":       info.State,
		"latency_ms":  info.Latency,
		"probe_ts":    info.ProbeTS,
		"note":        info.Note,
	}
	if !info.HasSub {
		row["reason"] = info.Reason
	}
	if cl, err := db.GetClient(d, in.ID, u.ID); err == nil && cl != nil && cl.Enabled {
		if uri, err := corecfg.ShareURI(in, cl); err == nil {
			row["uri"] = uri
		}
		if in.Profile == corecfg.ProfileWireGuard {
			row["wg_dial_host"] = cl.WGDialHost
			if conf, err := corecfg.WireGuardClientConf(in, cl, wgGuideForUserDB(d, u.ID)); err == nil {
				row["conf"] = conf
			}
		}
	}
	return row
}

func kidsRowJSON(n kidsNode, available bool, inList bool) map[string]any {
	row := map[string]any{
		"key":       selfuseEntryKids(n.FP),
		"kind":      "kids",
		"name":      n.Name,
		"profile":   n.Scheme,
		"host":      n.Host,
		"port":      n.Port,
		"uri":       n.URI,
		"available": available,
		"reason":    "",
		"in_list":   inList,
		"state":     "none",
	}
	if !available {
		row["reason"] = "kids 订阅里已下架"
		row["state"] = "down"
	}
	return row
}

// selfusePayload assembles the whole page: mode, counts, the personal
// list (in list order) and the picker pool (local groups + kids group).
func (s *Server) selfusePayload(u *db.User) map[string]any {
	d := s.DB
	mode := selfuseModeOn(d, u.ID)
	list := loadSelfuseList(d, u.ID)
	inList := map[string]bool{}
	for _, k := range list {
		inList[k] = true
	}
	over := s.serverOverMap()
	states := s.nodeStateMap()
	snap := loadKidsSnapshot(d)

	// Pool: every local inbound the admin is entitled to see.
	ids, _ := db.InboundIDsForUser(d, u)
	poolByID := map[int64]selfuseLocalInfo{}
	type poolGroup struct {
		ServerID   int64
		ServerName string
		Online     bool
		Rows       []map[string]any
	}
	groups := map[int64]*poolGroup{}
	var groupOrder []int64
	for _, id := range ids {
		in, err := db.GetInbound(d, id)
		if err != nil || in == nil {
			continue
		}
		info := s.localSelfuseInfo(in, u, over, states)
		if info.Reason == "skip" {
			continue
		}
		poolByID[id] = info
		g, ok := groups[in.ServerID]
		if !ok {
			g = &poolGroup{ServerID: in.ServerID, ServerName: in.ServerName, Online: in.ServerOnline != 0}
			groups[in.ServerID] = g
			groupOrder = append(groupOrder, in.ServerID)
		}
		g.Rows = append(g.Rows, localRowJSON(d, info, u, inList[selfuseEntryLocal(id)]))
	}
	sort.Slice(groupOrder, func(i, j int) bool {
		return groups[groupOrder[i]].ServerName < groups[groupOrder[j]].ServerName
	})
	poolGroups := make([]map[string]any, 0, len(groupOrder))
	for _, sid := range groupOrder {
		g := groups[sid]
		grp := map[string]any{
			"server_id":   g.ServerID,
			"server_name": g.ServerName,
			"online":      g.Online,
			"nodes":       g.Rows,
		}
		if srv, err := db.GetServer(d, sid); err == nil && srv != nil {
			grp["region_auto"] = srv.RegionAuto
			grp["region_manual"] = srv.RegionManual
			grp["region_effective"] = srv.RegionEffective
		}
		poolGroups = append(poolGroups, grp)
	}

	// Personal list rows, in list order.
	listRows := make([]map[string]any, 0, len(list))
	inSub := 0
	localInList, kidsInList := 0, 0
	for _, key := range list {
		if id, fp, ok := parseSelfuseEntry(key); ok && id > 0 {
			localInList++
			info, seen := poolByID[id]
			if !seen {
				in, err := db.GetInbound(d, id)
				if err != nil || in == nil {
					listRows = append(listRows, map[string]any{
						"key": key, "kind": "local", "id": id, "name": "节点已删除",
						"available": false, "reason": "节点已删除", "in_list": true, "state": "down",
					})
					continue
				}
				info = s.localSelfuseInfo(in, u, over, states)
			}
			row := localRowJSON(d, info, u, true)
			listRows = append(listRows, row)
			if info.HasSub {
				inSub++
			}
		} else if ok && fp != "" {
			kidsInList++
			if n, present := snap.nodeByFP(fp); present {
				listRows = append(listRows, kidsRowJSON(n, true, true))
				inSub++
			} else if n, known := snap.knownByFP(fp); known {
				listRows = append(listRows, kidsRowJSON(n, false, true))
			} else {
				listRows = append(listRows, map[string]any{
					"key": key, "kind": "kids", "name": "kids 节点",
					"available": false, "reason": "kids 订阅里已下架", "in_list": true, "state": "down",
				})
			}
		}
	}

	// kids pool rows.
	kidsRows := make([]map[string]any, 0, len(snap.Nodes))
	for _, n := range snap.Nodes {
		kidsRows = append(kidsRows, kidsRowJSON(n, true, inList[selfuseEntryKids(n.FP)]))
	}

	return map[string]any{
		"mode": mode,
		"counts": map[string]any{
			"list":   len(list),
			"in_sub": inSub,
			"local":  localInList,
			"kids":   kidsInList,
		},
		"list": listRows,
		"pool": map[string]any{
			"groups": poolGroups,
			"kids": map[string]any{
				"status": kidsStatusJSON(d),
				"nodes":  kidsRows,
			},
		},
	}
}

// --- handlers ---------------------------------------------------------

func (s *Server) requireSelfuseAdmin(w http.ResponseWriter, r *http.Request) *db.User {
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return nil
	}
	if u.Role != "admin" {
		jsonErr(w, http.StatusForbidden, "没有权限")
		return nil
	}
	return u
}

func (s *Server) handleSelfuseGet(w http.ResponseWriter, r *http.Request) {
	u := s.requireSelfuseAdmin(w, r)
	if u == nil {
		return
	}
	s.kidsSyncIfStale()
	jsonOK(w, s.selfusePayload(u))
}

// handleSelfuseEnable switches the admin to personal-list mode. The
// first switch imports the nodes that make up his subscription right
// now, so the subscription content is identical before and after.
func (s *Server) handleSelfuseEnable(w http.ResponseWriter, r *http.Request) {
	u := s.requireSelfuseAdmin(w, r)
	if u == nil {
		return
	}
	if selfuseModeOn(s.DB, u.ID) {
		jsonOK(w, s.selfusePayload(u))
		return
	}
	ids, err := currentSubInboundIDs(s.DB, u, s.serverOverMap())
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	entries := make([]string, 0, len(ids))
	for _, id := range ids {
		entries = append(entries, selfuseEntryLocal(id))
	}
	if err := saveSelfuseList(s.DB, u.ID, entries); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := db.SetSetting(s.DB, selfuseModeKey(u.ID), "1"); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	db.AddAudit(s.DB, &u.ID, "selfuse.enable", strconv.Itoa(len(entries)))
	jsonOK(w, s.selfusePayload(u))
}

// handleSelfusePutList replaces the personal list. Entries are
// validated: local ids must be inbounds the admin can see, kids keys
// must be known to the snapshot (current or delisted).
func (s *Server) handleSelfusePutList(w http.ResponseWriter, r *http.Request) {
	u := s.requireSelfuseAdmin(w, r)
	if u == nil {
		return
	}
	if !selfuseModeOn(s.DB, u.ID) {
		jsonErr(w, http.StatusBadRequest, "还没开启个人清单模式")
		return
	}
	var req struct {
		Entries []string `json:"entries"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	validLocal := map[int64]struct{}{}
	if ids, err := db.InboundIDsForUser(s.DB, u); err == nil {
		for _, id := range ids {
			validLocal[id] = struct{}{}
		}
	}
	snap := loadKidsSnapshot(s.DB)
	keep := make([]string, 0, len(req.Entries))
	seen := map[string]struct{}{}
	for _, key := range req.Entries {
		id, fp, ok := parseSelfuseEntry(key)
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if _, dup := seen[key]; dup {
			continue
		}
		if id > 0 {
			if _, ok := validLocal[id]; !ok {
				continue
			}
			if in, err := db.GetInbound(s.DB, id); err != nil || in == nil || !corecfg.UserFacing(in.Profile) {
				continue
			}
		} else {
			if _, known := snap.knownByFP(fp); !known {
				continue
			}
		}
		seen[key] = struct{}{}
		keep = append(keep, key)
	}
	if err := saveSelfuseList(s.DB, u.ID, keep); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	db.AddAudit(s.DB, &u.ID, "selfuse.list", strconv.Itoa(len(keep)))
	jsonOK(w, s.selfusePayload(u))
}

func (s *Server) handleSelfuseKidsSync(w http.ResponseWriter, r *http.Request) {
	u := s.requireSelfuseAdmin(w, r)
	if u == nil {
		return
	}
	s.syncKidsNow()
	jsonOK(w, s.selfusePayload(u))
}
