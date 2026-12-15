package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"liking/internal/corecfg"
	"liking/internal/db"
)

func inboundJSON(in *db.Inbound) map[string]any {
	st := corecfg.ParseSettings(in.Settings)
	m := map[string]any{
		"id":               in.ID,
		"server_id":        in.ServerID,
		"name":             in.Name,
		"profile":          in.Profile,
		"protocol":         in.Protocol,
		"network":          in.Network,
		"security":         in.Security,
		"core":             in.Core,
		"listen":           in.Listen,
		"port":             in.Port,
		"enabled":          in.Enabled,
		"settings":         st,
		"cert_id":          in.CertID,
		"line_kind":        in.LineKind,
		"exit_inbound_id":  in.ExitInboundID,
		"exit_uri":         in.ExitURI,
		"reject_cn":        in.RejectCN,
		"owner_user_id":    in.OwnerUserID,
		"entry_inbound_id": in.EntryInboundID,
		"auth_hold":        in.AuthHold,
		"user_facing":      corecfg.UserFacing(in.Profile),
		"created_at":       in.CreatedAt,
		"server_name":      in.ServerName,
		"server_host":      in.ServerHost,
		"server_online":    in.ServerOnline,
	}
	return m
}

type inboundReq struct {
	ServerID      int64           `json:"server_id"`
	Name          string          `json:"name"`
	Profile       string          `json:"profile"`
	Port          int             `json:"port"`
	Listen        string          `json:"listen"`
	Enabled       *bool           `json:"enabled"`
	Settings      json.RawMessage `json:"settings"`
	CertID        *int64          `json:"cert_id"`
	LineKind      string          `json:"line_kind"`
	ExitInboundID *int64          `json:"exit_inbound_id"`
	ExitURI       *string         `json:"exit_uri"`
	RejectCN      *bool           `json:"reject_cn"`
}

// inboundLiveRates picks the node-card speed. Other protocols trust the
// listen-port rate, which conntrack can see. Kernel WireGuard UDP creates no
// such rows, so a fresh 0 B/s must not hide the customer rate already shown
// on the user cards. A non-zero port rate is used only when no customer is
// moving, which is the agent overlay after that agent is upgraded.
func inboundLiveRates(profile string, portUp, portDown int64, portOK bool, userUp, userDown int64, userOK bool) (int64, int64, bool) {
	if profile == corecfg.ProfileWireGuard {
		if userOK && (userUp > 0 || userDown > 0) {
			return userUp, userDown, true
		}
		if portOK && (portUp > 0 || portDown > 0) {
			return portUp, portDown, true
		}
		if userOK {
			return userUp, userDown, true
		}
		return portUp, portDown, portOK
	}
	if portOK {
		return portUp, portDown, true
	}
	return userUp, userDown, userOK
}

func (s *Server) handleListInbounds(w http.ResponseWriter, r *http.Request) {
	list, err := db.ListInbounds(s.DB)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := db.ArrangeByDisplay(s.DB, db.CardInbounds, list, func(in *db.Inbound) int64 { return in.ID }); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	totals, _ := db.InboundTrafficTotals(s.DB)
	from7, to7 := dayRangeDB(s.DB, 7)
	daily7, _ := db.TrafficDailyByInbound(s.DB, from7, to7)
	out := make([]map[string]any, 0, len(list))
	for _, in := range list {
		m := inboundJSON(in)
		// v0.11.0 #9: the list payload used to carry every inbound's
		// full core settings JSON (0.5–3KB each) on every poll. List
		// rendering reads only three structural keys (chain hops, port
		// network, mieru transport), so the list now ships just those;
		// edit forms, parameter views and copy actions fetch
		// GET /inbounds/{id} on demand, and update calls may simply
		// omit settings (the update handler only overwrites it when a
		// non-empty one is sent).
		if st, ok := m["settings"].(corecfg.Settings); ok {
			slim := corecfg.Settings{}
			for _, k := range []string{"hops", "network", "transport"} {
				if v, has := st[k]; has {
					slim[k] = v
				}
			}
			m["settings"] = slim
			if in.Profile == corecfg.ProfileTailscale {
				// Tailscale node state is a sync state, not a probe:
				// joined (the control side knows the exit) plus the
				// agent's own latest report when fresh. No latency is
				// ever shown — nothing measures it.
				ts := map[string]any{
					"joined":     st.String("hs_node_id") != "",
					"tailnet_ip": st.String("tailnet_ip"),
					"online":     false,
					"dns_intact": true,
				}
				if rep := s.Hub.TSExitStatus(in.ServerID); rep != nil {
					ts["online"] = rep.LoggedIn && rep.Online
					ts["dns_intact"] = rep.DNSIntact
					if rep.NodeID != "" {
						ts["joined"] = true
					}
				}
				m["ts"] = ts
			}
		}
		if t, ok := totals[in.ID]; ok {
			m["used_up"] = t.Up
			m["used_down"] = t.Down
		}
		m["daily7"] = db.FillTrafficDays(from7, to7, daily7[in.ID])
		if s.Hub != nil {
			pu, pd, pok := s.Hub.PortLive(in.ServerID, in.Port)
			uu, ud, uok := s.Hub.InboundUserLive(in.ID)
			if up, down, ok := inboundLiveRates(in.Profile, pu, pd, pok, uu, ud, uok); ok {
				m["net_up_bps"] = up
				m["net_down_bps"] = down
			}
		}
		out = append(out, m)
	}
	jsonOK(w, map[string]any{"inbounds": out})
}

// handleGetInbound returns one inbound with its full settings —
// the on-demand counterpart to the settings-free list (v0.11.0 #9).
func (s *Server) handleGetInbound(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := db.GetInbound(s.DB, id)
	if err != nil || in == nil {
		jsonErr(w, http.StatusNotFound, "入站不存在")
		return
	}
	jsonOK(w, map[string]any{"inbound": inboundJSON(in)})
}

func (s *Server) handleCreateInbound(w http.ResponseWriter, r *http.Request) {
	var req inboundReq
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	if req.ServerID == 0 || !corecfg.Known(req.Profile) {
		jsonErr(w, http.StatusBadRequest, "需要服务器和协议")
		return
	}
	// v0.13.0 gray switch: creating a (single-machine) WireGuard node is
	// blocked while wg_direct_enabled is off. Editing an existing node is
	// not gated — the switch guards new-node creation only.
	if req.Profile == corecfg.ProfileWireGuard && !wgDirectEnabledSetting(s.DB) {
		jsonErr(w, http.StatusBadRequest, "WireGuard 单机直出还没开启，先到设置里打开「WireGuard 单机直出」开关")
		return
	}
	// v0.15.0: Tailscale creation is gated the same way, plus it needs
	// a configured Headscale, and the exit machine must not be the
	// Headscale machine (same-host client joins are a known-broken
	// Headscale configuration, plan §7-1).
	if req.Profile == corecfg.ProfileTailscale {
		if !tsEnabledSetting(s.DB) {
			jsonErr(w, http.StatusBadRequest, "Tailscale 还没开启，先到设置里打开「Tailscale 出口」开关")
			return
		}
		if !headscaleConfigured(s.DB) {
			jsonErr(w, http.StatusBadRequest, "先到设置里填好 Headscale 地址和 API key，再建 Tailscale 节点")
			return
		}
		if srv, err := db.GetServer(s.DB, req.ServerID); err == nil && srv != nil {
			hs := tsBareHost(headscaleURL(s.DB))
			for _, cand := range []string{srv.PublicHost, srv.ConnectIP} {
				if cand != "" && tsBareHost(cand) == hs && hs != "" {
					jsonErr(w, http.StatusBadRequest, "出口机不能和 Headscale 控制端是同一台机器，换一台实例建节点")
					return
				}
			}
		}
	}
	in := &db.Inbound{
		ServerID:      req.ServerID,
		Name:          strings.TrimSpace(req.Name),
		Profile:       req.Profile,
		Port:          req.Port,
		Listen:        req.Listen,
		Enabled:       true,
		Settings:      "{}",
		CertID:        req.CertID,
		LineKind:      req.LineKind,
		ExitInboundID: req.ExitInboundID,
	}
	if req.ExitURI != nil {
		in.ExitURI = strings.TrimSpace(*req.ExitURI)
	}
	if req.RejectCN != nil {
		in.RejectCN = *req.RejectCN
	}
	if req.Enabled != nil {
		in.Enabled = *req.Enabled
	}
	if len(req.Settings) > 0 {
		in.Settings = string(req.Settings)
	}
	if err := s.prepareInbound(in); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := db.CreateInbound(s.DB, in)
	if err != nil {
		if strings.Contains(err.Error(), "端口已被占用") {
			jsonErr(w, http.StatusConflict, err.Error())
			return
		}
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := corecfg.ProvisionAll(s.DB); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	u := userFromCtx(r.Context())
	db.AddAudit(s.DB, &u.ID, "inbound.create", created.Name)
	s.respondAfterApply(w, map[string]any{"inbound": inboundJSON(created)}, applyTargets(s, created)...)
}

func (s *Server) handleUpdateInbound(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := db.GetInbound(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "入站不存在")
		return
	}
	var req inboundReq
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	if strings.TrimSpace(req.Name) != "" {
		in.Name = strings.TrimSpace(req.Name)
	}
	if req.Port != 0 {
		in.Port = req.Port
	}
	if req.Listen != "" {
		in.Listen = req.Listen
	}
	if req.Enabled != nil {
		in.Enabled = *req.Enabled
	}
	if len(req.Settings) > 0 {
		in.Settings = string(req.Settings)
	}
	if req.CertID != nil {
		in.CertID = req.CertID
	}
	if req.LineKind != "" {
		in.LineKind = req.LineKind
	}
	if req.ExitInboundID != nil {
		in.ExitInboundID = req.ExitInboundID
	}
	if req.ExitURI != nil {
		in.ExitURI = strings.TrimSpace(*req.ExitURI)
	}
	if req.RejectCN != nil {
		in.RejectCN = *req.RejectCN
	}
	if err := s.prepareInbound(in); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := db.UpdateInbound(s.DB, in); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := corecfg.ProvisionAll(s.DB); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	fresh, _ := db.GetInbound(s.DB, in.ID)
	target := fresh
	if target == nil {
		target = in
	}
	ids := applyTargets(s, target)
	s.respondAfterApply(w, map[string]any{"inbound": inboundJSON(fresh)}, ids...)
}

func (s *Server) handleInboundShare(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := db.GetInbound(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "入站不存在")
		return
	}
	if !corecfg.UserFacing(in.Profile) {
		jsonErr(w, http.StatusBadRequest, "端口中转没有分享链接")
		return
	}
	if corecfg.ShareHost(in) == "" {
		jsonErr(w, http.StatusBadRequest, "节点未填写公开地址，也还没有上报连接 IP。先点「改」填 IP 或域名。")
		return
	}
	u := userFromCtx(r.Context())
	if u == nil {
		jsonErr(w, http.StatusUnauthorized, "未登录")
		return
	}
	c, err := db.GetClient(s.DB, in.ID, u.ID)
	if err == sql.ErrNoRows {
		s.provisionAndSyncUser(u)
		c, err = db.GetClient(s.DB, in.ID, u.ID)
	}
	if err != nil || c == nil {
		jsonErr(w, http.StatusBadRequest, "还没有当前账号在此节点的客户端。先打开用户页。")
		return
	}
	uri, err := corecfg.ShareURI(in, c)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	out := map[string]any{
		"uri":      uri,
		"username": u.Username,
		"profile":  in.Profile,
	}
	if in.Profile == corecfg.ProfileWireGuard {
		if conf, err := corecfg.WireGuardClientConf(in, c, s.wgGuideForUser(u.ID)); err == nil {
			out["conf"] = conf
		}
	}
	jsonOK(w, out)
}

func (s *Server) handleDeleteInbound(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := db.GetInbound(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "入站不存在")
		return
	}
	if refuseIfInUse(w, db.InboundInUse(s.DB, id)) {
		return
	}
	n, _ := db.CountExitsTo(s.DB, id)
	if list, err := db.ListInbounds(s.DB); err == nil {
		n += corecfg.CountHopsTo(list, id)
	}
	if n > 0 {
		jsonErr(w, http.StatusConflict, "仍有链式线路指向此入站")
		return
	}
	pkgIDs, _ := db.PackageIDsByInbound(s.DB, id)
	sid := in.ServerID
	peers := chainPeerServerIDs(s, in)
	if err := db.DeleteInbound(s.DB, id); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.syncForwardPackages(pkgIDs); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := corecfg.ProvisionAll(s.DB); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.respondAfterApply(w, map[string]any{"ok": true}, append([]int64{sid}, peers...)...)
}

func (s *Server) syncForwardPackages(packageIDs []int64) error {
	for _, id := range packageIDs {
		if err := s.syncPackageForwards(id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) prepareInbound(in *db.Inbound) error {
	var exit *db.Inbound
	if in.ExitInboundID != nil && *in.ExitInboundID != 0 {
		e, err := db.GetInbound(s.DB, *in.ExitInboundID)
		if err != nil {
			return err
		}
		exit = e
	} else {
		in.ExitInboundID = nil
	}
	if in.Profile == corecfg.ProfileTailscale && in.Port == 0 {
		in.Port = corecfg.TSDefaultPort
	}
	used, err := db.ListenPortsUsed(s.DB, in.ServerID, in.ID, 0)
	if err != nil {
		return err
	}
	ins, err := db.ListInboundsByServer(s.DB, in.ServerID)
	if err != nil {
		return err
	}
	corecfg.MarkReservedPorts(used, ins)
	if err := corecfg.MieruConflict(in, ins); err != nil {
		return err
	}
	if err := corecfg.TailscaleConflict(in, ins); err != nil {
		return err
	}
	if in.Port == 0 {
		srv, err := db.GetServer(s.DB, in.ServerID)
		if err != nil {
			return err
		}
		p, err := corecfg.PickFreePortRange(used, srv.PortMin, srv.PortMax)
		if err != nil {
			return err
		}
		in.Port = p
	} else if in.Port < 1 || in.Port > 65535 {
		return errPortInvalid
	} else if _, ok := used[in.Port]; ok {
		return errPortTaken
	}
	if in.LineKind == "chain" {
		st := corecfg.ParseSettings(in.Settings)
		hops := corecfg.ParseHops(st)
		lands := map[int64]*db.Inbound{}
		for _, h := range hops {
			if h.InboundID == 0 {
				continue
			}
			e, err := db.GetInbound(s.DB, h.InboundID)
			if err != nil {
				return fmt.Errorf("跳点不存在")
			}
			lands[e.ID] = e
		}
		var exitID int64
		if exit != nil {
			exitID = exit.ID
		}
		if err := corecfg.ApplyHopRelays(st, lands, in.ID, exitID); err != nil {
			return err
		}
		raw, err := st.Marshal()
		if err != nil {
			return err
		}
		in.Settings = raw
	}
	if in.ID == 0 && in.Profile == corecfg.ProfileWireGuard {
		all, err := db.ListInbounds(s.DB)
		if err != nil {
			return err
		}
		if err := corecfg.AssignFreshWireGuardNet(in, all); err != nil {
			return err
		}
	}
	if err := corecfg.Normalize(in, exit); err != nil {
		return err
	}
	if err := s.checkWireGuardNode(in); err != nil {
		return err
	}
	if in.LineKind == "chain" {
		in.RejectCN = false
	}
	if corecfg.NeedTLS(in.Profile) && in.CertID == nil {
		return errNeedCert
	}
	if corecfg.Reality(in.Profile) {
		srv, err := db.GetServer(s.DB, in.ServerID)
		if err != nil {
			return err
		}
		dest := corecfg.ParseSettings(in.Settings).String("dest")
		if corecfg.DestIsSelf(dest, srv.PublicHost, srv.ConnectIP) {
			return errRealitySelf
		}
	}
	return nil
}

type simpleError string

func (e simpleError) Error() string { return string(e) }

const (
	errNeedCert    simpleError = "该协议需要先上传 TLS 证书"
	errPortTaken   simpleError = "该服务器上端口已被占用"
	errPortInvalid simpleError = "端口范围 1–65535，或不填则随机"
	errRealitySelf simpleError = "REALITY dest 不能指向本机，否则无法伪装成真实网站"
)

func chainPeerServerIDs(s *Server, in *db.Inbound) []int64 {
	if in == nil || in.LineKind != "chain" {
		return nil
	}
	seen := map[int64]struct{}{}
	var ids []int64
	add := func(inboundID int64) {
		if inboundID == 0 {
			return
		}
		land, err := db.GetInbound(s.DB, inboundID)
		if err != nil || land == nil || land.ServerID == 0 {
			return
		}
		if _, ok := seen[land.ServerID]; ok {
			return
		}
		seen[land.ServerID] = struct{}{}
		ids = append(ids, land.ServerID)
	}
	if in.ExitInboundID != nil {
		add(*in.ExitInboundID)
	}
	for _, id := range corecfg.HopInboundIDs(in) {
		add(id)
	}
	return ids
}

func (s *Server) checkWireGuardNode(in *db.Inbound) error {
	if in == nil || in.Profile != corecfg.ProfileWireGuard {
		return nil
	}
	all, err := db.ListInbounds(s.DB)
	if err != nil {
		return err
	}
	return corecfg.ValidateWireGuardNode(in, all)
}

func applyTargets(s *Server, in *db.Inbound) []int64 {
	if in == nil {
		return nil
	}
	ids := append([]int64{in.ServerID}, chainPeerServerIDs(s, in)...)
	if touch, err := db.ForwardTouchServers(s.DB, in.ServerID); err == nil {
		ids = append(ids, touch...)
	}
	return ids
}

func (s *Server) respondAfterApply(w http.ResponseWriter, payload map[string]any, ids ...int64) {
	uniq := uniqueServerIDs(ids)
	s.syncServers(uniq...)
	if !s.waitSyncIdle(uniq, applyWait) {
		payload["apply"] = "queued"
		jsonOK(w, payload)
		return
	}
	for _, id := range uniq {
		srv, err := db.GetServer(s.DB, id)
		if err != nil || srv == nil || srv.Online != 1 || srv.LastError == "" {
			continue
		}
		payload["apply_error"] = srv.LastError
		break
	}
	if raw, ok := payload["inbound"].(map[string]any); ok {
		if n, ok := asInt64(raw["id"]); ok {
			if fresh, err := db.GetInbound(s.DB, n); err == nil {
				payload["inbound"] = inboundJSON(fresh)
			}
		}
	}
	jsonOK(w, payload)
}

func uniqueServerIDs(ids []int64) []int64 {
	seen := map[int64]struct{}{}
	var uniq []int64
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	return uniq
}

func asInt64(v any) (int64, bool) {
	switch t := v.(type) {
	case int64:
		return t, true
	case int:
		return int64(t), true
	case float64:
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		return n, err == nil
	default:
		return 0, false
	}
}

var busyPortRe = regexp.MustCompile(`(?:端口|占用端口)[^\d]{0,12}(\d{1,5})`)

func parseBusyPorts(msg string) []int {
	seen := map[int]struct{}{}
	var out []int
	add := func(p int) {
		if p < 1 || p > 65535 {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	if i := strings.Index(msg, "已跳过占用端口:"); i >= 0 {
		rest := msg[i+len("已跳过占用端口:"):]
		for _, part := range strings.FieldsFunc(rest, func(r rune) bool {
			return r == ',' || r == ';' || r == ' ' || r == '、' || r == '/'
		}) {
			p, err := strconv.Atoi(strings.TrimSpace(part))
			if err == nil {
				add(p)
			}
		}
	}
	for _, m := range busyPortRe.FindAllStringSubmatch(msg, -1) {
		p, _ := strconv.Atoi(m[1])
		add(p)
	}
	return out
}
