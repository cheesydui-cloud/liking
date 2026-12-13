package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"liking/internal/certs"
	"liking/internal/corecfg"
	"liking/internal/db"
	"liking/internal/geoip"
	"liking/internal/version"
	"liking/internal/wsproto"
)

const maxServedAgentBinary = 80 << 20

func corecfgCatalog() []corecfg.Meta { return corecfg.Catalog() }

func (s *Server) reconcileOnline(list []*db.Server) {
	for _, x := range list {
		if s.Hub.IsOnline(x.ID) {
			x.Online = 1
		} else if x.Online == 1 {
			x.Online = 0
			_ = db.MarkServerOffline(s.DB, x.ID)
		}
	}
}

func (s *Server) decorateServers(list []*db.Server) {
	s.reconcileOnline(list)
	totals, _ := db.ServerQuotaTotals(s.DB, list, db.ClockNow(s.DB))
	userCounts, _ := db.ServerUserCounts(s.DB)
	from7, to7 := dayRangeDB(s.DB, 7)
	daily7, _ := db.TrafficDailyByServer(s.DB, from7, to7)
	for _, x := range list {
		if x.RegionAuto == "" {
			// Backfill rows created before region detection existed (or
			// whose agent has not reconnected since): compute once from
			// the stored IP fields and cache it in the DB.
			_ = db.RefreshServerRegionAuto(s.DB, x)
		}
		x.Daily7 = db.FillTrafficDays(from7, to7, daily7[x.ID])
		x.Token = ""
		if t, ok := totals[x.ID]; ok {
			x.UsedUp = t.Up
			x.UsedDown = t.Down
		}
		x.OverQuota = db.ServerOverQuota(x, x.UsedUp+x.UsedDown)
		x.UserCount = userCounts[x.ID]
		// Real version comparison, not string inequality: an agent
		// NEWER than the panel (e.g. "0.10.0" vs panel "0.9.0", or a
		// future build) must not be flagged as needing an "upgrade".
		x.NeedsUpgrade = x.Online == 1 && x.AgentVer != "" && version.Compare(x.AgentVer, version.Version) < 0
		x.NeedsReinstall = x.Online == 1 && !version.CanRemoteUpgrade(x.AgentVer)
		x.CanPushCores = s.Hub.HasCap(x.ID, wsproto.CapCores)
		x.CanPushNft = s.Hub.HasCap(x.ID, wsproto.CapNFT)
		x.CanPushWG = s.Hub.HasCap(x.ID, wsproto.CapWG)
		x.CanRemoveWG = s.Hub.HasCap(x.ID, wsproto.CapWGRemove)
		x.CanAllowPort = s.Hub.HasCap(x.ID, wsproto.CapAllowPort)
		x.CanForward = s.Hub.HasCap(x.ID, wsproto.CapForward)
		x.CanSyncTime = s.Hub.HasCap(x.ID, wsproto.CapTime)
		x.CanTuneBBR = s.Hub.HasCap(x.ID, wsproto.CapBBR)
		if cc, qd, ok := s.Hub.TCP(x.ID); ok {
			x.HasTCP = true
			x.Congestion = cc
			x.Qdisc = qd
		}
		if skew, ntp, ok := s.Hub.Clock(x.ID); ok {
			x.HasClock = true
			x.ClockSkewMS = skew
			x.NTPSynced = ntp
		}
		if up, down, ok := s.Hub.Live(x.ID); ok {
			x.Live = true
			x.NetUpBps = up
			x.NetDownBps = down
		}
		if h, ok := s.Hub.Health(x.ID); ok {
			x.DiskFree = h.DiskFree
			x.DiskTotal = h.DiskTotal
			x.MemAvail = h.MemAvail
			x.MemTotal = h.MemTotal
			x.LoadMilli = h.LoadMilli
			x.Conns = h.Conns
			if h.HasCPU {
				x.HasCPU = true
				x.CPUPercent = h.CPUPercent
				x.CPUCores = h.CPUCores
				x.UptimeSec = h.UptimeSec
			}
			if len(h.CoresRunning) > 0 {
				x.CoresRunning = strings.Join(h.CoresRunning, ",")
			}
		}
	}
}

func (s *Server) serverOverMap() map[int64]bool {
	list, err := db.ListServers(s.DB)
	if err != nil {
		return nil
	}
	totals, _ := db.ServerQuotaTotals(s.DB, list, db.ClockNow(s.DB))
	out := map[int64]bool{}
	for _, x := range list {
		t := totals[x.ID]
		out[x.ID] = db.ServerOverQuota(x, t.Up+t.Down)
	}
	return out
}

func (s *Server) handleListServers(w http.ResponseWriter, r *http.Request) {
	list, err := db.ListServers(s.DB)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []*db.Server{}
	}
	s.decorateServers(list)
	if err := db.ArrangeByDisplay(s.DB, db.CardServers, list, func(srv *db.Server) int64 { return srv.ID }); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jsonOK(w, map[string]any{"servers": list})
}

func applyServerPortRange(srv *db.Server, minPtr, maxPtr *int) error {
	if minPtr == nil && maxPtr == nil {
		return nil
	}
	min, max := srv.PortMin, srv.PortMax
	if minPtr != nil {
		min = *minPtr
	}
	if maxPtr != nil {
		max = *maxPtr
	}
	nmin, nmax, err := corecfg.NormalizePortRange(min, max)
	if err != nil {
		return err
	}
	srv.PortMin, srv.PortMax = nmin, nmax
	return nil
}

func applyServerExpiry(srv *db.Server, expPtr *int64, resetPtr *int) error {
	if expPtr != nil {
		if *expPtr < 0 {
			return fmt.Errorf("到期时间无效")
		}
		srv.ExpiresAt = *expPtr
	}
	if resetPtr != nil {
		if *resetPtr < 0 || *resetPtr > 31 {
			return fmt.Errorf("流量重置日 0–31")
		}
		srv.TrafficResetDay = *resetPtr
	}
	return nil
}

// validRegionManual normalizes a region_manual value: empty means
// automatic detection; anything else must be a known country code.
func validRegionManual(v string) (string, bool) {
	v = geoip.Normalize(v)
	if v == "" {
		return "", true
	}
	if !geoip.ValidCountryCode(v) {
		return "", false
	}
	return v, true
}

func (s *Server) handleCreateServer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name            string `json:"name"`
		PublicHost      string `json:"public_host"`
		PortMin         *int   `json:"port_min"`
		PortMax         *int   `json:"port_max"`
		ExpiresAt       *int64 `json:"expires_at"`
		TrafficResetDay *int   `json:"traffic_reset_day"`
		DisableIPv6     *bool  `json:"disable_ipv6"`
		RegionManual    string `json:"region_manual"`
	}
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Name) == "" {
		jsonErr(w, http.StatusBadRequest, "需要名称")
		return
	}
	regionManual, ok := validRegionManual(req.RegionManual)
	if !ok {
		jsonErr(w, http.StatusBadRequest, "地区代码无效：需为两位国家代码或留空（自动识别）")
		return
	}
	dummy := &db.Server{PortMin: corecfg.DefaultPortMin, PortMax: corecfg.DefaultPortMax}
	if err := applyServerPortRange(dummy, req.PortMin, req.PortMax); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := applyServerExpiry(dummy, req.ExpiresAt, req.TrafficResetDay); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tok, err := db.RandomHex(20)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	srv, err := db.CreateServer(s.DB, strings.TrimSpace(req.Name), strings.TrimSpace(req.PublicHost), tok)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.DisableIPv6 != nil {
		dummy.DisableIPv6 = *req.DisableIPv6
	}
	dummy.RegionManual = regionManual
	need := srv.PortMin != dummy.PortMin || srv.PortMax != dummy.PortMax || srv.ExpiresAt != dummy.ExpiresAt || srv.TrafficResetDay != dummy.TrafficResetDay || dummy.DisableIPv6 || dummy.RegionManual != ""
	if need {
		srv.PortMin, srv.PortMax = dummy.PortMin, dummy.PortMax
		srv.ExpiresAt, srv.TrafficResetDay = dummy.ExpiresAt, dummy.TrafficResetDay
		srv.DisableIPv6 = dummy.DisableIPv6
		srv.RegionManual = dummy.RegionManual
		if err := db.UpdateServer(s.DB, srv); err != nil {
			jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	// public_host may already be a public IP at creation time; detect and
	// cache region_auto right away instead of waiting for the first hello.
	_ = db.RefreshServerRegionAuto(s.DB, srv)
	u := userFromCtx(r.Context())
	db.AddAudit(s.DB, &u.ID, "server.create", srv.Name)
	jsonOK(w, s.installFields(r, srv, map[string]any{"server": srv, "install": s.installCmd(r, srv)}))
}

func (s *Server) handleUpdateServer(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	srv, err := db.GetServer(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "服务器不存在")
		return
	}
	var req struct {
		Name            *string `json:"name"`
		PublicHost      *string `json:"public_host"`
		TrafficLimit    *int64  `json:"traffic_limit"`
		PortMin         *int    `json:"port_min"`
		PortMax         *int    `json:"port_max"`
		ExpiresAt       *int64  `json:"expires_at"`
		TrafficResetDay *int    `json:"traffic_reset_day"`
		DisableIPv6     *bool   `json:"disable_ipv6"`
		RegionManual    *string `json:"region_manual"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	if req.RegionManual != nil {
		v, ok := validRegionManual(*req.RegionManual)
		if !ok {
			jsonErr(w, http.StatusBadRequest, "地区代码无效：需为两位国家代码或留空（自动识别）")
			return
		}
		srv.RegionManual = v
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		srv.Name = strings.TrimSpace(*req.Name)
	}
	if req.PublicHost != nil {
		srv.PublicHost = strings.TrimSpace(*req.PublicHost)
	}
	if req.TrafficLimit != nil {
		if *req.TrafficLimit < 0 {
			jsonErr(w, http.StatusBadRequest, "流量上限无效")
			return
		}
		srv.TrafficLimit = *req.TrafficLimit
	}
	if err := applyServerPortRange(srv, req.PortMin, req.PortMax); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := applyServerExpiry(srv, req.ExpiresAt, req.TrafficResetDay); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.DisableIPv6 != nil {
		srv.DisableIPv6 = *req.DisableIPv6
	}
	if err := db.UpdateServer(s.DB, srv); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// public_host may have changed to a different IP; refresh the cached
	// auto region (region_manual is left untouched and still wins).
	_ = db.RefreshServerRegionAuto(s.DB, srv)
	touch, _ := db.ForwardTouchServers(s.DB, id)
	s.syncServers(append([]int64{id}, touch...)...)
	jsonOK(w, map[string]any{"server": srv})
}

func (s *Server) handleDeleteServer(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	if refuseIfInUse(w, db.ServerInUse(s.DB, id)) {
		return
	}
	s.Hub.Drop(id)
	if err := db.DeleteServer(s.DB, id); err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	jsonOK(w, map[string]any{"ok": true})
}

func (s *Server) handleSyncServer(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	if err := s.pushServer(id); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	jsonOK(w, map[string]any{"ok": true})
}

func (s *Server) handleCFDomains(w http.ResponseWriter, r *http.Request) {
	s.writeCFDomains(w, r, "", "")
}

func (s *Server) handleServerCFDomains(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	srv, err := db.GetServer(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "服务器不存在")
		return
	}
	s.writeCFDomains(w, r, srv.ConnectIP, srv.PublicHost)
}

func (s *Server) writeCFDomains(w http.ResponseWriter, r *http.Request, connectIP, publicHost string) {
	token, _ := db.GetSetting(s.DB, "cf_api_token")
	if strings.TrimSpace(token) == "" {
		jsonErr(w, http.StatusBadRequest, "请先在设置里保存 Cloudflare API Token")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	cf := &certs.Cloudflare{Token: token, API: s.CFAPI}
	domains, err := cf.ListHostNames(ctx, connectIP, publicHost)
	if err != nil {
		jsonErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if domains == nil {
		domains = []certs.HostName{}
	}
	serverIP := strings.TrimSpace(connectIP)
	if serverIP == "" {
		serverIP = strings.TrimSpace(publicHost)
	}
	jsonOK(w, map[string]any{
		"server_ip": serverIP,
		"domains":   domains,
	})
}

func (s *Server) handleServerInstall(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	srv, err := db.GetServer(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "服务器不存在")
		return
	}
	jsonOK(w, s.installFields(r, srv, map[string]any{"command": s.installCmd(r, srv), "token": srv.Token}))
}

const agentInstallCurl = "curl -fsSL --http1.1 --retry 5 --retry-delay 2 --connect-timeout 20"

func (s *Server) installFields(r *http.Request, srv *db.Server, extra map[string]any) map[string]any {
	base := panelURL(s.DB, r)
	out := map[string]any{
		"token":     srv.Token,
		"panel_url": base,
		"version":   version.Version,
		"insecure":  strings.HasPrefix(base, "http://"),
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func (s *Server) installCmd(r *http.Request, srv *db.Server) string {
	base := panelURL(s.DB, r)
	insecure := ""
	if strings.HasPrefix(base, "http://") {
		insecure = " --insecure"
	}
	return fmt.Sprintf("%s %s | bash -s -- --token %s%s", agentInstallCurl, shellQuote(base+"/v1/install-agent"), shellQuote(srv.Token), insecure)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func (s *Server) handleAgentBin(w http.ResponseWriter, r *http.Request) {
	arch := r.URL.Query().Get("arch")
	if arch == "" {
		arch = r.URL.Query().Get("GOARCH")
	}
	arch = normalizeArch(arch)
	osName := r.URL.Query().Get("os")
	if osName == "" {
		osName = "linux"
	}
	p := findAgentBinary(osName, arch)
	if p == "" {
		jsonErr(w, http.StatusNotFound, "面板没有对应架构的 agent 二进制，请在面板机执行 make dist")
		return
	}
	f, err := os.Open(p)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "读取 agent 失败")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == 0 || st.Size() > maxServedAgentBinary {
		jsonErr(w, http.StatusNotFound, "读取 agent 失败")
		return
	}
	sum, err := sha256File(f)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "计算校验失败")
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		jsonErr(w, http.StatusInternalServerError, "读取 agent 失败")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename=liking-agent")
	w.Header().Set("X-SHA256", sum)
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = io.Copy(w, f)
}

func sha256File(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func normalizeArch(a string) string {
	switch strings.ToLower(strings.TrimSpace(a)) {
	case "x86_64", "x64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	case "":
		return runtime.GOARCH
	default:
		return a
	}
}

func allowedAgentOS(goos string) bool {
	return goos == "linux"
}

func allowedAgentArch(arch string) bool {
	return arch == "amd64" || arch == "arm64"
}

func agentBinaryDirs() []string {
	dirs := []string{"/opt/liking-docker", "/usr/local/sbin"}
	extra := strings.TrimSpace(os.Getenv("LIKING_AGENT_DIR"))
	if extra == "" || !filepath.IsAbs(extra) || strings.Contains(extra, "..") {
		return dirs
	}
	return append([]string{extra}, dirs...)
}

func findAgentBinary(goos, arch string) string {
	goos = strings.ToLower(strings.TrimSpace(goos))
	arch = strings.ToLower(strings.TrimSpace(arch))
	if goos == "" || arch == "" {
		return ""
	}
	if strings.ContainsAny(goos, `/\`) || strings.ContainsAny(arch, `/\`) {
		return ""
	}
	if strings.Contains(goos, "..") || strings.Contains(arch, "..") {
		return ""
	}
	if !allowedAgentOS(goos) || !allowedAgentArch(arch) {
		return ""
	}
	name := "liking-agent-" + goos + "-" + arch
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(dir, name))
		if runtime.GOOS == goos && runtime.GOARCH == arch {
			candidates = append(candidates, filepath.Join(dir, "liking-agent"))
		}
	}
	for _, dir := range agentBinaryDirs() {
		candidates = append(candidates, filepath.Join(dir, name))
	}
	candidates = append(candidates, filepath.Join("bin", name), filepath.Join(".", name))
	if runtime.GOOS == goos && runtime.GOARCH == arch {
		candidates = append(candidates, filepath.Join("bin", "liking-agent"), filepath.Join(".", "liking-agent"))
	}
	return pickAgentBinary(candidates)
}

// pickAgentBinary prefers a file that matches this panel version. A Docker Hub
// upgrade replaces the image but leaves the previous agent on the host mount.
// The first large file used to win, so one-click upgrade kept reading that old
// build.
func pickAgentBinary(candidates []string) string {
	fallback := ""
	for _, p := range candidates {
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Size() <= 1<<20 {
			continue
		}
		if fallback == "" {
			fallback = p
		}
		ok, err := agentBinaryHasVersion(p, version.Version)
		if err == nil && ok {
			return p
		}
	}
	return fallback
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	list, err := db.ListAudit(s.DB, 200)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []*db.Audit{}
	}
	jsonOK(w, map[string]any{"audit": list, "version": version.Version})
}
