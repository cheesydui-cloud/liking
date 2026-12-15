package server

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"liking/internal/corecfg"
	"liking/internal/db"
	"liking/internal/version"
)

func (s *Server) handleBulkUsers(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Users []struct {
			Username  string `json:"username"`
			Password  string `json:"password"`
			Remark    string `json:"remark"`
			PackageID *int64 `json:"package_id"`
			Days      int    `json:"days"`
			Months    int    `json:"months"`
			ExpiresAt int64  `json:"expires_at"`
		} `json:"users"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	if len(req.Users) == 0 {
		jsonErr(w, http.StatusBadRequest, "没有用户")
		return
	}
	if len(req.Users) > 200 {
		jsonErr(w, http.StatusBadRequest, "一次最多 200 个")
		return
	}
	admin := userFromCtx(r.Context())
	type row struct {
		Username        string `json:"username"`
		Password        string `json:"password,omitempty"`
		SubToken        string `json:"sub_token,omitempty"`
		ExpiresAt       int64  `json:"expires_at,omitempty"`
		PkgExpires      int64  `json:"package_expires_at,omitempty"`
		PackageName     string `json:"package_name,omitempty"`
		Remark          string `json:"remark,omitempty"`
		SpeedLimit      int64  `json:"speed_limit,omitempty"`
		TrafficCap      int64  `json:"traffic_cap,omitempty"`
		TrafficResetDay int    `json:"traffic_reset_day,omitempty"`
		Error           string `json:"error,omitempty"`
		OK              bool   `json:"ok"`
	}
	out := make([]row, 0, len(req.Users))
	okN := 0
	for _, item := range req.Users {
		name, nameErr := normalizeUsername(item.Username)
		rec := row{Username: name}
		if nameErr != nil {
			rec.Error = nameErr.Error()
			out = append(out, rec)
			continue
		}
		pw := strings.TrimSpace(item.Password)
		if pw == "" {
			p, err := randomPassword(10)
			if err != nil {
				rec.Error = err.Error()
				out = append(out, rec)
				continue
			}
			pw = p
		} else if len(pw) < 6 {
			rec.Error = "密码至少 6 位"
			out = append(out, rec)
			continue
		}
		exp, expErr := resolveCreateExpiry(s.DB, item.ExpiresAt, item.Days, item.Months)
		if expErr != nil {
			rec.Error = expErr.Error()
			out = append(out, rec)
			continue
		}
		var pkg *db.Package
		if item.PackageID != nil {
			got, getErr := db.GetPackage(s.DB, *item.PackageID)
			if getErr != nil || got == nil {
				rec.Error = "套餐不存在"
				out = append(out, rec)
				continue
			}
			pkg = got
		}
		hash, err := HashPassword(pw)
		if err != nil {
			rec.Error = err.Error()
			out = append(out, rec)
			continue
		}
		u, err := db.CreateUserConfigured(s.DB, name, hash, pw, "user", item.Remark, exp, pkg, anniversaryResetDay(s.DB, pkg))
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				rec.Error = "用户名已存在"
			} else {
				rec.Error = err.Error()
			}
			out = append(out, rec)
			continue
		}
		s.provisionAndSyncUser(u)
		rec.OK = true
		rec.Password = pw
		rec.SubToken = u.SubToken
		rec.ExpiresAt = u.ExpiresAt
		rec.PkgExpires = u.PkgExpires
		rec.PackageName = u.PackageName
		rec.Remark = u.Remark
		rec.SpeedLimit = u.SpeedLimit
		rec.TrafficCap = u.TrafficCap
		rec.TrafficResetDay = u.TrafficResetDay
		okN++
		out = append(out, rec)
	}
	if admin != nil {
		db.AddAudit(s.DB, &admin.ID, "user.bulk", fmt.Sprintf("%d/%d", okN, len(req.Users)))
	}
	jsonOK(w, map[string]any{"ok": okN, "total": len(req.Users), "users": out})
}

type facingNode struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Profile      string `json:"profile"`
	ServerName   string `json:"server_name"`
	ServerID     int64  `json:"server_id"`
	ServerOnline int    `json:"server_online"`
	LineKind     string `json:"line_kind"`
	UsedUp       int64  `json:"used_up"`
	UsedDown     int64  `json:"used_down"`
	PeriodUp     int64  `json:"period_up"`
	PeriodDown   int64  `json:"period_down"`
	URI          string `json:"uri,omitempty"`
	Conf         string `json:"conf,omitempty"`
	Starred      bool   `json:"starred,omitempty"`
	// WGDialHost is the viewer's own WireGuard endpoint override for
	// this node ("" = default endpoint). WireGuard nodes only.
	WGDialHost string `json:"wg_dial_host,omitempty"`
}

type hiddenNode struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	ServerName string `json:"server_name"`
	Reason     string `json:"reason"`
}

func (s *Server) handleMeNodes(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	ids, err := db.InboundIDsForUser(s.DB, u)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	starred := []int64{}
	if u.Role == "admin" {
		starred = loadStarredIDs(s.DB, u.ID)
		if selfuseModeOn(s.DB, u.ID) {
			// v0.12.0 compat: in personal-list mode the "starred" the
			// portal pages render is the local part of the personal
			// list, so /my/nodes and the chains page agree with the
			// self-use page about what enters the subscription.
			starred = selfuseLocalIDs(s.DB, u.ID)
		}
	}
	nodes, hidden := s.listFacingNodes(ids, u, true, starred)
	extra, extraHidden := s.trafficNodesForUser(u, true)
	nodes = append(nodes, extra...)
	hidden = append(hidden, extraHidden...)
	announce, _ := db.GetSetting(s.DB, "announce")
	pkgName, pkgGuide, _ := db.UserPackageGuide(s.DB, u.ID)
	jsonOK(w, map[string]any{
		"nodes":         nodes,
		"hidden":        hidden,
		"starred":       starred,
		"announce":      announce,
		"package_name":  pkgName,
		"package_guide": pkgGuide,
	})
}

func (s *Server) handleMeStarred(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	if u.Role != "admin" {
		jsonErr(w, http.StatusForbidden, "没有权限")
		return
	}
	var req struct {
		InboundIDs []int64 `json:"inbound_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	if selfuseModeOn(s.DB, u.ID) {
		// v0.12.0 compat: in personal-list mode a starred write becomes
		// a list write — the local entries are replaced by the posted
		// set, kids entries keep their places at the end of the list.
		current := loadSelfuseList(s.DB, u.ID)
		next := make([]string, 0, len(req.InboundIDs))
		seen := map[int64]struct{}{}
		for _, id := range req.InboundIDs {
			if id <= 0 {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			next = append(next, selfuseEntryLocal(id))
		}
		for _, key := range current {
			if _, fp, ok := parseSelfuseEntry(key); ok && fp != "" {
				next = append(next, key)
			}
		}
		if err := saveSelfuseList(s.DB, u.ID, next); err != nil {
			jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		jsonOK(w, map[string]any{"starred": selfuseLocalIDs(s.DB, u.ID)})
		return
	}
	valid := map[int64]struct{}{}
	if list, err := db.ListInbounds(s.DB); err == nil {
		for _, in := range list {
			if in != nil && corecfg.UserFacing(in.Profile) {
				valid[in.ID] = struct{}{}
			}
		}
	}
	keep := make([]int64, 0, len(req.InboundIDs))
	seen := map[int64]struct{}{}
	for _, id := range req.InboundIDs {
		if _, ok := valid[id]; !ok {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		keep = append(keep, id)
	}
	raw, err := json.Marshal(keep)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := db.SetSetting(s.DB, starredSettingKey(u.ID), string(raw)); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jsonOK(w, map[string]any{"starred": keep})
}

func (s *Server) handleUserNodes(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil || id <= 0 {
		jsonErr(w, http.StatusBadRequest, "无效用户")
		return
	}
	u, err := db.GetUser(s.DB, id)
	if err != nil || u == nil {
		jsonErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	ids, err := db.InboundIDsForUser(s.DB, u)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	nodes, hidden := s.listFacingNodes(ids, nil, false, nil)
	extra, extraHidden := s.trafficNodesForUser(u, false)
	nodes = append(nodes, extra...)
	hidden = append(hidden, extraHidden...)
	// The admin preview doubles as the place the admin maintains a
	// user's WireGuard front address, so fill the current override in
	// (the list call above runs viewer-less and never sees clients).
	for i := range nodes {
		if nodes[i].Profile != corecfg.ProfileWireGuard {
			continue
		}
		if cl, err := db.GetClient(s.DB, nodes[i].ID, u.ID); err == nil && cl != nil {
			nodes[i].WGDialHost = cl.WGDialHost
		}
	}
	jsonOK(w, map[string]any{"nodes": nodes, "hidden": hidden})
}

func (s *Server) handlePackageNodes(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil || id <= 0 {
		jsonErr(w, http.StatusBadRequest, "无效套餐")
		return
	}
	p, err := db.GetPackage(s.DB, id)
	if err != nil || p == nil {
		jsonErr(w, http.StatusNotFound, "套餐不存在")
		return
	}
	ids, err := db.PackageInboundIDs(s.DB, p)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	nodes, hidden := s.listFacingNodes(ids, nil, false, nil)
	extra, extraHidden := s.trafficNodesForPackage(p.ID)
	nodes = append(nodes, extra...)
	hidden = append(hidden, extraHidden...)
	jsonOK(w, map[string]any{"nodes": nodes, "hidden": hidden})
}

func (s *Server) listFacingNodes(ids []int64, viewer *db.User, withURI bool, starred []int64) ([]facingNode, []hiddenNode) {
	over := s.serverOverMap()
	out := []facingNode{}
	hidden := []hiddenNode{}
	starSet := map[int64]struct{}{}
	for _, id := range starred {
		starSet[id] = struct{}{}
	}
	var totals map[int64]db.TrafficSum
	period := map[int64]db.TrafficSum{}
	if viewer != nil {
		totals, _ = db.UserInboundTrafficTotals(s.DB, viewer.ID)
		from, to := dayRangeDB(s.DB, 14)
		if list, err := db.TrafficByInbound(s.DB, from, to, viewer.ID); err == nil {
			for _, t := range list {
				period[t.ID] = db.TrafficSum{Up: t.Up, Down: t.Down}
			}
		}
	}
	for _, id := range ids {
		in, err := db.GetInbound(s.DB, id)
		if err != nil || in == nil {
			continue
		}
		reason := inboundSkipReason(s.DB, in, over)
		if reason == "skip" {
			continue
		}
		if reason != "" {
			hidden = append(hidden, hiddenNode{
				ID:         in.ID,
				Name:       in.Name,
				ServerName: in.ServerName,
				Reason:     reason,
			})
			continue
		}
		kind := in.LineKind
		if kind == "" {
			kind = "direct"
		}
		n := facingNode{
			ID:           in.ID,
			Name:         in.Name,
			Host:         corecfg.ShareHost(in),
			Port:         in.Port,
			Profile:      in.Profile,
			ServerName:   in.ServerName,
			ServerID:     in.ServerID,
			ServerOnline: in.ServerOnline,
			LineKind:     kind,
		}
		if totals != nil {
			if t, ok := totals[in.ID]; ok {
				n.UsedUp = t.Up
				n.UsedDown = t.Down
			}
		}
		if t, ok := period[in.ID]; ok {
			n.PeriodUp = t.Up
			n.PeriodDown = t.Down
		}
		if _, ok := starSet[in.ID]; ok {
			n.Starred = true
		}
		if withURI && viewer != nil {
			if cl, err := db.GetClient(s.DB, in.ID, viewer.ID); err == nil && cl != nil && cl.Enabled {
				if uri, err := corecfg.ShareURI(in, cl); err == nil {
					n.URI = uri
				}
				if in.Profile == corecfg.ProfileWireGuard {
					n.WGDialHost = cl.WGDialHost
					if conf, err := corecfg.WireGuardClientConf(in, cl, s.wgGuideForUser(viewer.ID)); err == nil {
						n.Conf = conf
					}
				}
			}
		}
		out = append(out, n)
	}
	return out, hidden
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	list, err := db.ListSessionCounts(s.DB)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jsonOK(w, map[string]any{"sessions": list})
}

func (s *Server) handleTrafficCSV(w http.ResponseWriter, r *http.Request) {
	n := queryDays(r)
	from, to := dayRangeDB(s.DB, n)
	users, err := db.TrafficByUser(s.DB, from, to)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="liking-traffic-`+from+`-`+to+`.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"user_id", "username", "up", "down", "raw"})
	for _, u := range users {
		_ = cw.Write([]string{
			strconv.FormatInt(u.ID, 10),
			u.Name,
			strconv.FormatInt(u.Up, 10),
			strconv.FormatInt(u.Down, 10),
			strconv.FormatInt(u.Up+u.Down, 10),
		})
	}
	cw.Flush()
}

func (s *Server) handleTrafficMonth(w http.ResponseWriter, r *http.Request) {
	now := db.ClockNow(s.DB)
	from := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
	to := now.Format("2006-01-02")
	days, err := db.TrafficSeries(s.DB, from, to, 0, 0)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	users, err := db.TrafficByUser(s.DB, from, to)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var raw int64
	for _, p := range days {
		raw += p.Up + p.Down
	}
	jsonOK(w, map[string]any{
		"month":    db.ClockMonth(s.DB),
		"from":     from,
		"to":       to,
		"days":     db.FillTrafficDays(from, to, days),
		"users":    users,
		"raw":      raw,
		"version":  version.Version,
		"timezone": db.Timezone(s.DB),
	})
}
