package server

import (
	"database/sql"
	"net/http"
	"strings"

	"liking/internal/corecfg"
	"liking/internal/db"
)

// wgGuideForUser resolves the user-visible guide of the package bound to
// a user. It is the one resolution path for every .conf call site and the
// portal, so the header and the portal can never show different texts.
func (s *Server) wgGuideForUser(userID int64) string {
	return wgGuideForUserDB(s.DB, userID)
}

func wgGuideForUserDB(d *sql.DB, userID int64) string {
	if d == nil || userID <= 0 {
		return ""
	}
	_, guide, err := db.UserPackageGuide(d, userID)
	if err != nil {
		return ""
	}
	return guide
}

// setWGDialHost is the shared write path for the per-user WireGuard
// endpoint override. The admin ("专属连接地址") and the user ("前置地址")
// write the same clients.wg_dial_host field through here, so validation
// and semantics are identical no matter who filled it.
func (s *Server) setWGDialHost(w http.ResponseWriter, inboundID, userID int64, raw string) {
	in, err := db.GetInbound(s.DB, inboundID)
	if err != nil || in == nil {
		jsonErr(w, http.StatusNotFound, "节点不存在")
		return
	}
	if in.Profile != corecfg.ProfileWireGuard {
		jsonErr(w, http.StatusBadRequest, "只有 WireGuard 节点能设置连接地址")
		return
	}
	value := strings.TrimSpace(raw)
	if err := corecfg.ValidWGDialHost(value); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c, err := db.GetClient(s.DB, inboundID, userID)
	if err == sql.ErrNoRows {
		s.provisionAndSyncUser(mustUser(s.DB, userID))
		c, err = db.GetClient(s.DB, inboundID, userID)
	}
	if err != nil || c == nil {
		jsonErr(w, http.StatusBadRequest, "该用户在此节点还没有客户端")
		return
	}
	if err := db.SetClientWGDialHost(s.DB, inboundID, userID, value); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	c.WGDialHost = value
	out := map[string]any{"wg_dial_host": value}
	if uri, err := corecfg.ShareURI(in, c); err == nil {
		out["uri"] = uri
	}
	if conf, err := corecfg.WireGuardClientConf(in, c, s.wgGuideForUser(userID)); err == nil {
		out["conf"] = conf
	}
	jsonOK(w, out)
}

func mustUser(d *sql.DB, id int64) *db.User {
	u, err := db.GetUser(d, id)
	if err != nil {
		return nil
	}
	return u
}

// handleMeSetDialHost lets a user set their own front address for one of
// their WireGuard nodes: PUT /api/me/nodes/{id}/dial-host {"wg_dial_host"}.
// An empty value clears the override.
func (s *Server) handleMeSetDialHost(w http.ResponseWriter, r *http.Request) {
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	id, err := chiID(r, "id")
	if err != nil || id <= 0 {
		jsonErr(w, http.StatusBadRequest, "无效节点")
		return
	}
	var req struct {
		WGDialHost string `json:"wg_dial_host"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	s.setWGDialHost(w, id, u.ID, req.WGDialHost)
}

// handleAdminSetUserDialHost is the admin side of the same field:
// PUT /api/users/{id}/wg-dial-host {"inbound_id", "wg_dial_host"}.
func (s *Server) handleAdminSetUserDialHost(w http.ResponseWriter, r *http.Request) {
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
	var req struct {
		InboundID  int64  `json:"inbound_id"`
		WGDialHost string `json:"wg_dial_host"`
	}
	if err := decodeJSON(r, &req); err != nil || req.InboundID <= 0 {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	s.setWGDialHost(w, req.InboundID, u.ID, req.WGDialHost)
}
