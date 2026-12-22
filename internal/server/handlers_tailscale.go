package server

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"liking/internal/corecfg"
	"liking/internal/db"
	"liking/internal/headscale"
)

// Tailscale HTTP surface (v0.15.0):
//   - user portal: GET /api/me/tailscale, desktop key, auth-id
//     approval, device rename/delete;
//   - admin: the same approval as an assist action on a user, a
//     status readout, and a stored-settings health check.
//
// The portal payload never contains another user's data, the
// Headscale API key, or any exit auth key. The one secret it can
// return is the caller's own desktop pre-auth key, inside the
// desktop command they asked for — that key is their credential.

func tsDeviceJSON(dv *db.TSDevice) map[string]any {
	return map[string]any{
		"id":            dv.ID,
		"name":          dv.Name,
		"tailnet_ip":    dv.TailnetIP,
		"online":        dv.Online,
		"expired":       dv.Expired,
		"last_seen":     dv.LastSeen,
		"registered_at": dv.RegisteredAt,
	}
}

// tsPortalPayload assembles everything the portal Tailscale card
// renders. It is read-only: registration and keys have their own
// POST endpoints.
func (s *Server) tsPortalPayload(u *db.User) map[string]any {
	d := s.DB
	entitled, _ := db.UserHasTSAccess(d, u.ID)
	out := map[string]any{
		"configured":   headscaleConfigured(d),
		"enabled":      tsEnabledSetting(d),
		"entitled":     entitled,
		"login_server": headscaleURL(d),
		"device_limit": tsDeviceLimit(d),
		"devices":      []map[string]any{},
		"exits":        []map[string]any{},
		"notice":       "",
		"key_set":      false,
		"key_exp":      int64(0),
	}
	if row, err := db.GetTSUser(d, u.ID); err == nil && row != nil {
		out["notice"] = row.Notice
		out["key_set"] = row.DesktopKey != ""
		out["key_exp"] = row.DesktopKeyExp
	}
	devices, _ := db.ListTSDevicesByUser(d, u.ID)
	live := 0
	for _, dv := range devices {
		out["devices"] = append(out["devices"].([]map[string]any), tsDeviceJSON(dv))
		if !dv.Expired {
			live++
		}
	}
	out["device_count"] = live
	inbounds, _ := db.ListInbounds(d)
	for _, in := range inbounds {
		if in == nil || in.Profile != corecfg.ProfileTailscale || !in.Enabled {
			continue
		}
		st := corecfg.ParseSettings(in.Settings)
		exit := map[string]any{
			"id":         in.ID,
			"name":       in.Name,
			"hostname":   corecfg.TSHostnameFor(in),
			"tailnet_ip": st.String("tailnet_ip"),
			"joined":     st.String("hs_node_id") != "",
			"online":     false,
		}
		if rep := s.Hub.TSExitStatus(in.ServerID); rep != nil {
			exit["online"] = rep.LoggedIn && rep.Online
			if rep.NodeID != "" && st.String("hs_node_id") == "" {
				exit["joined"] = true
			}
		}
		out["exits"] = append(out["exits"].([]map[string]any), exit)
	}
	return out
}

func (s *Server) handleMeTailscale(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	jsonOK(w, s.tsPortalPayload(u))
}

// handleMeTSDesktopKey issues (or reuses) the caller's desktop
// pre-auth key and returns the one-line join command containing it.
func (s *Server) handleMeTSDesktopKey(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	if entitled, _ := db.UserHasTSAccess(s.DB, u.ID); !entitled {
		jsonErr(w, http.StatusForbidden, "你的套餐里没有 Tailscale 节点")
		return
	}
	c := hsClient(s.DB)
	if c == nil {
		jsonErr(w, http.StatusBadRequest, "管理员还没配置 Tailscale 控制端")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	key, exp, err := s.issueTSDesktopKey(ctx, c, u.ID)
	if err != nil {
		jsonErr(w, http.StatusBadGateway, "签发密钥失败: "+err.Error())
		return
	}
	jsonOK(w, map[string]any{
		"key":        key,
		"expires_at": exp,
		"command":    fmt.Sprintf("tailscale up --login-server %s --authkey %s", headscaleURL(s.DB), key),
	})
}

// handleMeTSResetDesktopKey revokes the caller's desktop pre-auth
// key (weekly scan 2026-12-21 S-08). The key is reusable for 7
// days, so a leaked join command is a standing credential; this is
// the user's stop-loss. Unlike the entitlement-loss path (best
// effort, nobody is watching), a failure to expire on Headscale is
// reported and the local copy is KEPT, so the user can retry —
// clearing it locally while it stays valid upstream would hide a
// live credential. Expiring a pre-auth key does not disconnect
// devices that already registered with it; those are removed in
// the device list (the portal copy says so).
func (s *Server) handleMeTSResetDesktopKey(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	row, err := db.GetTSUser(s.DB, u.ID)
	if err != nil || row == nil || row.DesktopKey == "" {
		jsonErr(w, http.StatusBadRequest, "你还没有桌面密钥，不需要重置")
		return
	}
	c := hsClient(s.DB)
	if c == nil {
		jsonErr(w, http.StatusBadRequest, "管理员还没配置 Tailscale 控制端")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := c.ExpirePreAuthKey(ctx, headscale.ID(strconv.FormatInt(row.HSUserID, 10)), row.DesktopKey); err != nil {
		if he, ok := err.(*headscale.Error); !ok || he.Status != http.StatusNotFound {
			jsonErr(w, http.StatusBadGateway, "作废失败，旧密钥仍然有效，请重试: "+err.Error())
			return
		}
	}
	row.DesktopKey = ""
	row.DesktopKeyExp = 0
	if err := db.UpsertTSUser(s.DB, row); err != nil {
		jsonErr(w, http.StatusInternalServerError, "本地记录清除失败，请重试")
		return
	}
	jsonOK(w, map[string]any{"ok": true})
}

// tsRegisterDevice approves one interactive registration for a user.
// Shared by the portal (self) and the admin assist action.
func (s *Server) tsRegisterDevice(w http.ResponseWriter, userID int64, authID string) {
	authID = strings.TrimSpace(authID)
	if authID == "" {
		jsonErr(w, http.StatusBadRequest, "请填 App 里显示的 auth-id")
		return
	}
	if entitled, _ := db.UserHasTSAccess(s.DB, userID); !entitled {
		jsonErr(w, http.StatusForbidden, "该用户的套餐里没有 Tailscale 节点")
		return
	}
	c := hsClient(s.DB)
	if c == nil {
		jsonErr(w, http.StatusBadRequest, "管理员还没配置 Tailscale 控制端")
		return
	}
	// Serialize count → approve → refresh as one critical section:
	// the limit check reads the local device table, which only
	// reflects a registration after the refresh at the bottom of
	// this function, so two requests in flight together would both
	// see room and both get approved past tsDeviceLimit.
	s.tsRegMu.Lock()
	defer s.tsRegMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	row, err := s.ensureTSUser(ctx, c, userID)
	if err != nil {
		jsonErr(w, http.StatusBadGateway, "准备控制端账号失败: "+err.Error())
		return
	}
	devices, _ := db.ListTSDevicesByUser(s.DB, userID)
	live := 0
	for _, dv := range devices {
		if !dv.Expired {
			live++
		}
	}
	if live >= tsDeviceLimit(s.DB) {
		jsonErr(w, http.StatusBadRequest, fmt.Sprintf("设备数已达上限 %d 台，先删掉不用的设备再添加", tsDeviceLimit(s.DB)))
		return
	}
	node, err := c.RegisterNode(ctx, row.HSName, authID)
	if err != nil {
		jsonErr(w, http.StatusBadGateway, "批准失败（auth-id 可能已过期，回 App 重新登录一次再粘贴）: "+err.Error())
		return
	}
	// Refresh the device map right away so the portal shows the new
	// device without waiting for the sync loop.
	if nodes, lerr := c.ListNodes(ctx); lerr == nil {
		exitsUser, eerr := s.ensureTSExitsUser(ctx, c)
		if eerr == nil {
			s.syncTSDevices(ctx, c, nodes, exitsUser)
		}
	}
	_ = node
	_ = db.SetTSUserNotice(s.DB, userID, "")
	jsonOK(w, map[string]any{"ok": true})
}

func (s *Server) handleMeTSRegister(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	var req struct {
		AuthID string `json:"auth_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	s.tsRegisterDevice(w, u.ID, req.AuthID)
}

// handleAdminTSRegister is the assist path: a user who cannot manage
// the auth-id paste sends it to support, the admin approves it here.
func (s *Server) handleAdminTSRegister(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil || id <= 0 {
		jsonErr(w, http.StatusBadRequest, "无效用户")
		return
	}
	if _, err := db.GetUser(s.DB, id); err != nil {
		jsonErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	var req struct {
		AuthID string `json:"auth_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	s.tsRegisterDevice(w, id, req.AuthID)
}

func validTSDeviceName(name string) bool {
	if name == "" || len(name) > 63 {
		return false
	}
	for i, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-'
		if !ok || (r == '-' && (i == 0 || i == len(name)-1)) {
			return false
		}
	}
	return true
}

func (s *Server) handleMeTSRenameDevice(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	id, err := chiID(r, "id")
	if err != nil || id <= 0 {
		jsonErr(w, http.StatusBadRequest, "无效设备")
		return
	}
	dv, err := db.GetTSDevice(s.DB, id)
	if err != nil || dv == nil || dv.UserID != u.ID {
		jsonErr(w, http.StatusNotFound, "设备不存在")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	name := strings.ToLower(strings.TrimSpace(req.Name))
	if !validTSDeviceName(name) {
		jsonErr(w, http.StatusBadRequest, "设备名只能用小写字母、数字和连字符，1–63 位，首尾不能是连字符")
		return
	}
	c := hsClient(s.DB)
	if c == nil {
		jsonErr(w, http.StatusBadRequest, "管理员还没配置 Tailscale 控制端")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if dv.HSNodeID != "" {
		if err := c.RenameNode(ctx, headscale.ID(dv.HSNodeID), name); err != nil {
			jsonErr(w, http.StatusBadGateway, "改名失败: "+err.Error())
			return
		}
	}
	dv.Name = name
	_ = db.UpdateTSDevice(s.DB, dv)
	jsonOK(w, map[string]any{"ok": true, "device": tsDeviceJSON(dv)})
}

func (s *Server) handleMeTSDeleteDevice(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	id, err := chiID(r, "id")
	if err != nil || id <= 0 {
		jsonErr(w, http.StatusBadRequest, "无效设备")
		return
	}
	dv, err := db.GetTSDevice(s.DB, id)
	if err != nil || dv == nil || dv.UserID != u.ID {
		jsonErr(w, http.StatusNotFound, "设备不存在")
		return
	}
	c := hsClient(s.DB)
	if c != nil && dv.HSNodeID != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err := c.DeleteNode(ctx, headscale.ID(dv.HSNodeID)); err != nil {
			if he, ok := err.(*headscale.Error); !ok || he.Status != http.StatusNotFound {
				jsonErr(w, http.StatusBadGateway, "删除失败: "+err.Error())
				return
			}
		}
	}
	_ = db.DeleteTSDevice(s.DB, dv.ID)
	jsonOK(w, map[string]any{"ok": true})
}

// handleTSStatus is the admin readout: sync state, per-server
// unattributed bytes, and the exit waiting list.
func (s *Server) handleTSStatus(w http.ResponseWriter, r *http.Request) {
	out := s.tsStateJSON()
	unmatched := map[string]any{}
	servers, _ := db.ListServers(s.DB)
	for _, srv := range servers {
		if b := s.Hub.TSUnmatchedBytes(srv.ID); b > 0 {
			unmatched[fmt.Sprint(srv.ID)] = b
		}
	}
	out["unmatched_bytes"] = unmatched
	jsonOK(w, out)
}

// handleHeadscaleCheck probes the stored Headscale connection.
func (s *Server) handleHeadscaleCheck(w http.ResponseWriter, r *http.Request) {
	c := hsClient(s.DB)
	if c == nil {
		jsonErr(w, http.StatusBadRequest, "先填写 Headscale 地址和 API key 并保存")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	users, err := c.ListUsers(ctx)
	if err != nil {
		jsonOK(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	nodes, _ := c.ListNodes(ctx)
	keyExp := int64(0)
	if keys, kerr := c.ListAPIKeys(ctx); kerr == nil {
		keyExp = tsOwnAPIKeyExpiry(keys, headscaleAPIKey(s.DB))
	}
	jsonOK(w, map[string]any{
		"ok":          true,
		"users":       len(users),
		"nodes":       len(nodes),
		"api_key_exp": keyExp,
	})
}
