package server

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"liking/internal/corecfg"
	"liking/internal/db"
	"liking/internal/wsproto"
)

func randomPassword(n int) (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	if n < 6 {
		n = 10
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := make([]byte, n)
	for i := range b {
		out[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(out), nil
}

// adminUserView exposes the stored login password to admin APIs for 名片 copy.
// Session /me never uses this wrapper.
func adminUserView(u *db.User) any {
	pw := ""
	if u != nil && u.Role != "admin" {
		pw = u.PasswordPlain
	}
	return adminUserViewPW(u, pw)
}

type userLiveNode struct {
	ServerID    int64  `json:"server_id"`
	ServerName  string `json:"server_name"`
	InboundID   int64  `json:"inbound_id"`
	InboundName string `json:"inbound_name"`
	UpBps       int64  `json:"up_bps"`
	DownBps     int64  `json:"down_bps"`
	CanKick     bool   `json:"can_kick"`
}

func adminUserViewPW(u *db.User, loginPW string) any {
	return adminUserViewLive(u, loginPW, nil)
}

func adminUserViewLive(u *db.User, loginPW string, live []userLiveNode) any {
	return adminUserViewWG(u, loginPW, live, "")
}

func adminUserViewWG(u *db.User, loginPW string, live []userLiveNode, wgStats string) any {
	return adminUserViewMarked(u, loginPW, live, wgStats, false)
}

func adminUserViewMarked(u *db.User, loginPW string, live []userLiveNode, wgStats string, tgBound bool) any {
	if u == nil {
		return nil
	}
	type view struct {
		*db.User
		Password  string         `json:"password,omitempty"`
		LiveNodes []userLiveNode `json:"live_nodes,omitempty"`
		WGStats   string         `json:"wg_stats,omitempty"`
		TGBound   bool           `json:"tg_bound,omitempty"`
	}
	pw := ""
	if u.Role != "admin" {
		pw = loginPW
	}
	return view{User: u, Password: pw, LiveNodes: live, WGStats: wgStats, TGBound: tgBound}
}

// userWGStats tells the card why a WireGuard rate is zero. An older agent
// never sends kernel peers, so a measured 0 B/s would hide that. VLESS-only
// users stay empty and keep their own rate.
func (s *Server) userWGStats(uid int64) string {
	if s == nil || s.Hub == nil || s.DB == nil || uid <= 0 {
		return ""
	}
	list, err := db.ListClientsByUser(s.DB, uid)
	if err != nil || len(list) == 0 {
		return ""
	}
	worst := ""
	seen := map[int64]struct{}{}
	for _, c := range list {
		if c == nil || !c.Enabled || strings.HasPrefix(c.Email, "relay.") {
			continue
		}
		in, err := db.GetInbound(s.DB, c.InboundID)
		if err != nil || in == nil || !in.Enabled || in.Profile != corecfg.ProfileWireGuard {
			continue
		}
		if _, ok := seen[in.ServerID]; ok {
			continue
		}
		seen[in.ServerID] = struct{}{}
		srv, err := db.GetServer(s.DB, in.ServerID)
		if err != nil || srv == nil || srv.Online != 1 {
			if worst != "unmatched" && worst != "missing" {
				worst = "offline"
			}
			continue
		}
		switch s.Hub.WGStats(in.ServerID) {
		case "unmatched":
			return "unmatched"
		case "missing":
			worst = "missing"
		default:
			if worst == "" {
				worst = "ok"
			}
		}
	}
	if worst == "ok" {
		return ""
	}
	return worst
}

func (s *Server) userLiveNodes(uid int64) []userLiveNode {
	parts := s.Hub.UserLiveParts(uid)
	if len(parts) == 0 {
		return nil
	}
	out := make([]userLiveNode, 0, len(parts))
	for _, p := range parts {
		n := userLiveNode{
			ServerID:  p.ServerID,
			InboundID: p.InboundID,
			UpBps:     p.Up,
			DownBps:   p.Down,
			CanKick:   s.Hub.HasCap(p.ServerID, wsproto.CapKick),
		}
		if in, err := db.GetInbound(s.DB, p.InboundID); err == nil && in != nil {
			n.InboundName = in.Name
			n.ServerName = in.ServerName
		}
		if n.ServerName == "" {
			if srv, err := db.GetServer(s.DB, p.ServerID); err == nil && srv != nil {
				n.ServerName = srv.Name
			}
		}
		out = append(out, n)
	}
	return out
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	list, err := db.ListUsers(s.DB)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := db.ArrangeByDisplay(s.DB, db.CardUsers, list, func(u *db.User) int64 { return u.ID }); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	bound, err := db.TGBoundIDs(s.DB)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	lastActive, _ := db.UserLastActiveDays(s.DB)
	from7, to7 := dayRangeDB(s.DB, 7)
	daily7, _ := db.TrafficDailyByUser(s.DB, from7, to7)
	out := make([]any, 0, len(list))
	for _, u := range list {
		if day, ok := lastActive[u.ID]; ok {
			u.LastActiveDay = &day
		}
		if pts, ok := daily7[u.ID]; ok {
			u.Daily7 = db.FillTrafficDays(from7, to7, pts)
		}
		if up, down, ok := s.Hub.UserLive(u.ID); ok {
			u.NetUpBps = up
			u.NetDownBps = down
		}
		_, tgBound := bound[u.ID]
		out = append(out, adminUserViewMarked(u, "", s.userLiveNodes(u.ID), s.userWGStats(u.ID), tgBound))
	}
	jsonOK(w, map[string]any{"users": out})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username  string `json:"username"`
		Password  string `json:"password"`
		Remark    string `json:"remark"`
		Role      string `json:"role"`
		PackageID *int64 `json:"package_id"`
		ExpiresAt int64  `json:"expires_at"`
		Days      int    `json:"days"`
		Months    int    `json:"months"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	name, err := normalizeUsername(req.Username)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Username = name
	generated := ""
	if strings.TrimSpace(req.Password) == "" {
		pw, err := randomPassword(10)
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		req.Password = pw
		generated = pw
	} else if len(req.Password) < 6 {
		jsonErr(w, http.StatusBadRequest, "密码至少 6 位")
		return
	}
	if req.Role == "" {
		req.Role = "user"
	}
	if req.Role == "admin" {
		jsonErr(w, http.StatusBadRequest, "不能再创建管理员")
		return
	}
	if req.Role != "user" {
		jsonErr(w, http.StatusBadRequest, "角色无效")
		return
	}
	exp, err := resolveCreateExpiry(s.DB, req.ExpiresAt, req.Days, req.Months)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var pkg *db.Package
	if req.PackageID != nil {
		pkg, err = db.GetPackage(s.DB, *req.PackageID)
		if err != nil || pkg == nil {
			jsonErr(w, http.StatusBadRequest, "套餐不存在")
			return
		}
	}
	hash, err := HashPassword(req.Password)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	u, err := db.CreateUserConfigured(s.DB, req.Username, hash, req.Password, req.Role, req.Remark, exp, pkg, anniversaryResetDay(s.DB, pkg))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			jsonErr(w, http.StatusConflict, "用户名已存在")
		} else {
			jsonErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.provisionAndSyncUser(u)
	admin := userFromCtx(r.Context())
	if admin != nil {
		db.AddAudit(s.DB, &admin.ID, "user.create", u.Username)
	}
	pw := req.Password
	if generated != "" {
		pw = generated
	}
	out := map[string]any{"user": adminUserViewPW(u, pw)}
	if pw != "" {
		out["password"] = pw
	}
	jsonOK(w, out)
}

// extendUserExpiry extends an expiry by whole days, counting from
// now when the current expiry is already past. It reports false when
// the result would overflow int64 — the single-edit path always had
// this guard; the batch path silently wrapped before v0.11.0 #15
// funnelled both through here.
func extendUserExpiry(base, days, now int64) (int64, bool) {
	if base < now {
		base = now
	}
	delta := days * 24 * 3600
	if base > math.MaxInt64-delta {
		return 0, false
	}
	return base + delta, true
}

// syncUserPackageExpiry mirrors a user's expiry onto their package
// binding (user_packages carries its own expires_at and UserAccessOK
// checks both copies — see BUG-03). It writes the HTTP error itself
// and reports whether the caller may continue.
func (s *Server) syncUserPackageExpiry(w http.ResponseWriter, userID, expiresAt int64) bool {
	if err := db.SetPackageExpiry(s.DB, userID, expiresAt); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return false
	}
	return true
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	u, err := db.GetUser(s.DB, id)
	if err != nil || u == nil {
		jsonErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	oldPkgID := int64(0)
	hadPkg := u.PackageID != nil
	if hadPkg {
		oldPkgID = *u.PackageID
	}
	var req struct {
		Username           *string         `json:"username"`
		Remark             *string         `json:"remark"`
		Enabled            *bool           `json:"enabled"`
		ExpiresAt          *int64          `json:"expires_at"`
		Days               *int            `json:"days"`
		PackageID          *int64          `json:"package_id"`
		Unbind             bool            `json:"unbind_package"`
		TrafficLimit       json.RawMessage `json:"traffic_limit"`
		ExtendDays         *int            `json:"extend_days"`
		Password           *string         `json:"password"`
		TrafficResetDay    *int            `json:"traffic_reset_day"`
		SpeedLimit         *int64          `json:"speed_limit"`
		SubRulePreset      *string         `json:"sub_rule_preset"`
		SubRuleCategories  *[]string       `json:"sub_rule_categories"`
		SiteDenyCategories *[]string       `json:"site_deny_categories"`
		SiteDenyDomains    *[]string       `json:"site_deny_domains"`
		SiteFilterMode     *string         `json:"site_filter_mode"`
		AllowIPs           *[]string       `json:"allow_ips"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	if req.Username != nil {
		name, err := normalizeUsername(*req.Username)
		if err != nil {
			jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if name != u.Username {
			if u.Role == "admin" {
				jsonErr(w, http.StatusBadRequest, "请在设置里修改管理员用户名")
				return
			}
			other, err := db.GetUserByName(s.DB, name)
			if err == nil && other != nil && other.ID != u.ID {
				jsonErr(w, http.StatusConflict, "用户名已存在")
				return
			}
			if err != nil && err != sql.ErrNoRows {
				jsonErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			u.Username = name
		}
	}
	if req.Remark != nil {
		u.Remark = *req.Remark
	}
	if req.Enabled != nil {
		u.Enabled = *req.Enabled
	}
	if req.ExpiresAt != nil {
		if *req.ExpiresAt < 0 {
			jsonErr(w, http.StatusBadRequest, "到期时间无效")
			return
		}
		u.ExpiresAt = *req.ExpiresAt
	}
	if req.Days != nil {
		if *req.Days < 0 {
			jsonErr(w, http.StatusBadRequest, "天数无效")
			return
		}
		if *req.Days == 0 {
			u.ExpiresAt = 0
		} else {
			got, err := expiryFromDays(*req.Days)
			if err != nil {
				jsonErr(w, http.StatusBadRequest, err.Error())
				return
			}
			u.ExpiresAt = got
		}
	}
	if req.ExtendDays != nil {
		if *req.ExtendDays < 0 || *req.ExtendDays > maxUserDays {
			jsonErr(w, http.StatusBadRequest, "天数无效")
			return
		}
		if *req.ExtendDays > 0 {
			exp, ok := extendUserExpiry(u.ExpiresAt, int64(*req.ExtendDays), time.Now().Unix())
			if !ok {
				jsonErr(w, http.StatusBadRequest, "到期时间无效")
				return
			}
			u.ExpiresAt = exp
		}
	}
	if len(req.TrafficLimit) > 0 && string(req.TrafficLimit) != "null" {
		var n int64
		if err := json.Unmarshal(req.TrafficLimit, &n); err != nil || n < 0 {
			jsonErr(w, http.StatusBadRequest, "流量上限无效")
			return
		}
		u.TrafficLimit = &n
	} else if string(req.TrafficLimit) == "null" {
		u.TrafficLimit = nil
	}
	if req.TrafficResetDay != nil {
		if *req.TrafficResetDay < 0 || *req.TrafficResetDay > 31 {
			jsonErr(w, http.StatusBadRequest, "重置日无效")
			return
		}
		u.TrafficResetDay = *req.TrafficResetDay
	}
	if req.SpeedLimit != nil {
		if !corecfg.ValidSpeedKBps(*req.SpeedLimit) {
			jsonErr(w, http.StatusBadRequest, "限速无效")
			return
		}
		u.SpeedLimit = *req.SpeedLimit
	}
	if req.SubRulePreset != nil {
		if !corecfg.ValidUserSubRulePreset(*req.SubRulePreset) {
			jsonErr(w, http.StatusBadRequest, "规则模式无效")
			return
		}
		u.SubRulePreset = corecfg.NormalizeUserSubRulePreset(*req.SubRulePreset)
		if u.SubRulePreset == "" {
			u.SubRuleCategories = []string{}
		}
	}
	if req.SubRuleCategories != nil {
		if u.SubRulePreset == "" {
			u.SubRuleCategories = []string{}
		} else {
			u.SubRuleCategories = corecfg.NormalizeCategoryNames(*req.SubRuleCategories)
		}
	}
	if req.SiteFilterMode != nil || req.SiteDenyCategories != nil || req.SiteDenyDomains != nil {
		mode := u.SiteFilterMode
		cats := u.SiteDenyCategories
		doms := u.SiteDenyDomains
		if req.SiteFilterMode != nil {
			mode = *req.SiteFilterMode
		}
		if req.SiteDenyCategories != nil {
			cats = *req.SiteDenyCategories
		}
		if req.SiteDenyDomains != nil {
			doms = *req.SiteDenyDomains
		}
		nmode, err := corecfg.NormalizeSiteFilterMode(mode)
		if err != nil {
			jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		deny, err := corecfg.NormalizeSiteDeny(cats, doms)
		if err != nil {
			jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if req.SiteFilterMode != nil && nmode == "" {
			u.SiteFilterMode = ""
			u.SiteDenyCategories = []string{}
			u.SiteDenyDomains = []string{}
		} else {
			if nmode == "" && !deny.Empty() {
				nmode = corecfg.SiteFilterDeny
			}
			if nmode == corecfg.SiteFilterAllow && deny.Empty() {
				jsonErr(w, http.StatusBadRequest, "只允许至少选一个网站")
				return
			}
			if nmode == corecfg.SiteFilterDeny && deny.Empty() {
				nmode = ""
			}
			if nmode == "" {
				deny = corecfg.SiteDeny{}
			}
			u.SiteFilterMode = nmode
			u.SiteDenyCategories = deny.Categories
			u.SiteDenyDomains = deny.Domains
		}
	}
	if req.AllowIPs != nil {
		ips, err := corecfg.NormalizeAllowIPs(*req.AllowIPs)
		if err != nil {
			jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		u.AllowIPs = ips
	}
	var pendingHash, pendingPlain string
	if req.Password != nil {
		pw := strings.TrimSpace(*req.Password)
		if pw != "" {
			if u.Role == "admin" {
				jsonErr(w, http.StatusBadRequest, "管理员请在账号页修改密码")
				return
			}
			if len(pw) < 6 {
				jsonErr(w, http.StatusBadRequest, "密码至少 6 位")
				return
			}
			hash, err := HashPassword(pw)
			if err != nil {
				jsonErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			pendingHash = hash
			pendingPlain = pw
		}
	}
	if err := db.UpdateUser(s.DB, u); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			jsonErr(w, http.StatusConflict, "用户名已存在")
			return
		}
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if pendingHash != "" {
		if err := db.SetUserPassword(s.DB, u.ID, pendingHash); err != nil {
			jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := db.SetUserPasswordPlain(s.DB, u.ID, pendingPlain); err != nil {
			jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		_ = db.DeleteSessionsForUser(s.DB, u.ID)
		if _, err := db.RotateSubToken(s.DB, u.ID); err != nil {
			jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if req.Unbind {
		if err := db.UnbindUserPackage(s.DB, u.ID); err != nil {
			jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else if req.PackageID != nil {
		same := hadPkg && oldPkgID == *req.PackageID
		if !same {
			if err := db.BindUserPackage(s.DB, u.ID, *req.PackageID, u.ExpiresAt); err != nil {
				jsonErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if p, err := db.GetPackage(s.DB, *req.PackageID); err == nil {
				if req.SpeedLimit == nil {
					u.SpeedLimit = p.SpeedLimit
				}
				if req.SubRulePreset == nil && req.SubRuleCategories == nil {
					u.SubRulePreset = p.SubRulePreset
					u.SubRuleCategories = append([]string{}, p.SubRuleCategories...)
				}
				if req.SiteFilterMode == nil && req.SiteDenyCategories == nil && req.SiteDenyDomains == nil {
					u.SiteFilterMode = p.SiteFilterMode
					u.SiteDenyCategories = append([]string{}, p.SiteDenyCategories...)
					u.SiteDenyDomains = append([]string{}, p.SiteDenyDomains...)
				}
				_ = db.UpdateUser(s.DB, u)
			}
		} else if req.ExpiresAt != nil || req.Days != nil || req.ExtendDays != nil {
			if !s.syncUserPackageExpiry(w, u.ID, u.ExpiresAt) {
				return
			}
		}
	} else if req.ExtendDays != nil || req.Days != nil || req.ExpiresAt != nil {
		if !s.syncUserPackageExpiry(w, u.ID, u.ExpiresAt) {
			return
		}
	}
	if fresh, err := db.GetUser(s.DB, u.ID); err == nil && fresh != nil {
		u = fresh
	}
	if err := db.SyncUserForwards(s.DB, u); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.provisionAndSyncUser(u)
	jsonOK(w, map[string]any{"user": adminUserView(u)})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	if u.ID == id {
		jsonErr(w, http.StatusBadRequest, "不能删除当前登录账号")
		return
	}
	servers, err := db.DeleteOwnedInbounds(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := db.DeleteUser(s.DB, id); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := corecfg.ProvisionAll(s.DB); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.syncServers(servers...)
	jsonOK(w, map[string]any{"ok": true})
}

func (s *Server) handleResetTraffic(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	if err := db.ResetUserTraffic(s.DB, id); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	u, err := db.GetUser(s.DB, id)
	if err != nil || u == nil {
		jsonErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	s.provisionAndSyncUser(u)
	jsonOK(w, map[string]any{"ok": true, "user": adminUserView(u)})
}

func (s *Server) handleSetUserTraffic(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil || id <= 0 {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	var req struct {
		Bytes *int64 `json:"bytes"`
	}
	if err := decodeJSON(r, &req); err != nil || req.Bytes == nil {
		jsonErr(w, http.StatusBadRequest, "请填写已用流量")
		return
	}
	u, err := db.GetUser(s.DB, id)
	if err != nil || u == nil {
		jsonErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	if u.Role == "admin" {
		jsonErr(w, http.StatusBadRequest, "不能修改管理员流量")
		return
	}
	if err := db.SetUserBilledTraffic(s.DB, id, *req.Bytes); err != nil {
		if err == sql.ErrNoRows {
			jsonErr(w, http.StatusNotFound, "用户不存在")
			return
		}
		if errors.Is(err, db.ErrUsedNegative) || errors.Is(err, db.ErrUsedTooBig) {
			jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		jsonErr(w, http.StatusInternalServerError, "保存失败")
		return
	}
	fresh, err := db.GetUser(s.DB, id)
	if err != nil || fresh == nil {
		jsonErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	if admin := userFromCtx(r.Context()); admin != nil {
		db.AddAudit(s.DB, &admin.ID, "user.set_traffic", fresh.Username+" "+strconv.FormatInt(*req.Bytes, 10))
	}
	s.provisionAndSyncUser(fresh)
	jsonOK(w, map[string]any{"ok": true, "user": adminUserView(fresh)})
}

func (s *Server) handleRotateSub(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	tok, err := db.RotateSubToken(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jsonOK(w, map[string]any{"sub_token": tok})
}

func (s *Server) handleRotateMeSub(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	tok, err := db.RotateSubToken(s.DB, u.ID)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	fresh, err := db.GetUser(s.DB, u.ID)
	if err == nil && fresh != nil {
		u = fresh
	} else {
		u.SubToken = tok
	}
	db.AddAudit(s.DB, &u.ID, "user.rotate_sub", u.Username)
	jsonOK(w, map[string]any{"sub_token": tok, "user": u})
}

func (s *Server) handleBatchUsers(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs    []int64 `json:"ids"`
		Action string  `json:"action"`
		Days   int     `json:"days"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	if len(req.IDs) == 0 {
		jsonErr(w, http.StatusBadRequest, "没有用户")
		return
	}
	if len(req.IDs) > 200 {
		jsonErr(w, http.StatusBadRequest, "一次最多 200 个")
		return
	}
	action := strings.TrimSpace(req.Action)
	switch action {
	case "extend", "reset_traffic", "enable", "disable":
	default:
		jsonErr(w, http.StatusBadRequest, "操作无效")
		return
	}
	if action == "extend" && (req.Days <= 0 || req.Days > maxUserDays) {
		jsonErr(w, http.StatusBadRequest, "天数无效")
		return
	}
	admin := userFromCtx(r.Context())
	type row struct {
		ID    int64  `json:"id"`
		Error string `json:"error,omitempty"`
		OK    bool   `json:"ok"`
	}
	out := make([]row, 0, len(req.IDs))
	okN := 0
	seen := map[int64]struct{}{}
	for _, id := range req.IDs {
		rec := row{ID: id}
		if id <= 0 {
			rec.Error = "无效 ID"
			out = append(out, rec)
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		u, err := db.GetUser(s.DB, id)
		if err != nil || u == nil {
			rec.Error = "用户不存在"
			out = append(out, rec)
			continue
		}
		if u.Role == "admin" {
			rec.Error = "不能批量操作管理员"
			out = append(out, rec)
			continue
		}
		switch action {
		case "extend":
			exp, ok := extendUserExpiry(u.ExpiresAt, int64(req.Days), time.Now().Unix())
			if !ok {
				rec.Error = "到期时间无效"
				out = append(out, rec)
				continue
			}
			u.ExpiresAt = exp
			if err := db.UpdateUser(s.DB, u); err != nil {
				rec.Error = err.Error()
				out = append(out, rec)
				continue
			}
			// BUG-03: user_packages carries its own expires_at and
			// UserAccessOK checks both copies. Dropping this error used
			// to report success while the user stayed blocked by the
			// stale package expiry.
			if err := db.SetPackageExpiry(s.DB, u.ID, u.ExpiresAt); err != nil {
				rec.Error = "同步套餐到期失败: " + err.Error()
				out = append(out, rec)
				continue
			}
		case "reset_traffic":
			if err := db.ResetUserTraffic(s.DB, u.ID); err != nil {
				rec.Error = err.Error()
				out = append(out, rec)
				continue
			}
		case "enable":
			u.Enabled = true
			if err := db.UpdateUser(s.DB, u); err != nil {
				rec.Error = err.Error()
				out = append(out, rec)
				continue
			}
		case "disable":
			u.Enabled = false
			if err := db.UpdateUser(s.DB, u); err != nil {
				rec.Error = err.Error()
				out = append(out, rec)
				continue
			}
		}
		if fresh, err := db.GetUser(s.DB, u.ID); err == nil && fresh != nil {
			u = fresh
		}
		s.provisionAndSyncUser(u)
		rec.OK = true
		okN++
		out = append(out, rec)
	}
	if admin != nil {
		db.AddAudit(s.DB, &admin.ID, "user.batch", action+" "+strconv.Itoa(okN)+"/"+strconv.Itoa(len(req.IDs)))
	}
	jsonOK(w, map[string]any{"ok": okN, "total": len(req.IDs), "users": out})
}

func (s *Server) handleSetUserPassword(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	target, err := db.GetUser(s.DB, id)
	if err != nil || target == nil {
		jsonErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	if target.Role == "admin" {
		jsonErr(w, http.StatusBadRequest, "管理员请在账号页修改密码")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	generated := ""
	req.Password = strings.TrimSpace(req.Password)
	if req.Password == "" {
		pw, err := randomPassword(10)
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		req.Password = pw
		generated = pw
	} else if len(req.Password) < 6 {
		jsonErr(w, http.StatusBadRequest, "密码至少 6 位")
		return
	}
	hash, err := HashPassword(req.Password)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := db.SetUserPassword(s.DB, id, hash); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := db.SetUserPasswordPlain(s.DB, id, req.Password); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = db.DeleteSessionsForUser(s.DB, id)
	tok, err := db.RotateSubToken(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := map[string]any{"ok": true, "password": req.Password, "sub_token": tok}
	if generated != "" {
		out["password"] = generated
	}
	jsonOK(w, out)
}

func (s *Server) handleUserCard(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	u, err := db.GetUser(s.DB, id)
	if err != nil || u == nil {
		jsonErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	pw := ""
	if u.Role != "admin" {
		pw = u.PasswordPlain
	}
	jsonOK(w, map[string]any{
		"password":  pw,
		"panel_url": panelURL(s.DB, r),
		"sub_token": u.SubToken,
		"user":      adminUserView(u),
	})
}

func (s *Server) handleRememberPassword(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	u, err := db.GetUser(s.DB, id)
	if err != nil || u == nil {
		jsonErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	if u.Role == "admin" {
		jsonErr(w, http.StatusBadRequest, "管理员不保存明文密码")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	pw := strings.TrimSpace(req.Password)
	if len(pw) < 6 {
		jsonErr(w, http.StatusBadRequest, "密码至少 6 位")
		return
	}
	if !checkPassword(u.PasswordHash, pw) {
		jsonErr(w, http.StatusBadRequest, "密码不对，订阅没有更换")
		return
	}
	if err := db.SetUserPasswordPlain(s.DB, id, pw); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if admin := userFromCtx(r.Context()); admin != nil {
		db.AddAudit(s.DB, &admin.ID, "user.remember_password", u.Username)
	}
	jsonOK(w, map[string]any{"ok": true, "password": pw, "sub_token": u.SubToken})
}

func (s *Server) handleForgetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	u, err := db.GetUser(s.DB, id)
	if err != nil || u == nil {
		jsonErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	if u.Role == "admin" {
		jsonErr(w, http.StatusBadRequest, "管理员不保存明文密码")
		return
	}
	if err := db.ClearUserPasswordPlain(s.DB, id); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jsonOK(w, map[string]any{"ok": true})
}
