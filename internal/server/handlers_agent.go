package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"liking/internal/corecfg"
	"liking/internal/db"
	"liking/internal/version"
	"liking/internal/wsproto"
)

// upgradeAllParallel keeps a few agents downloading at once. Unbounded
// parallel downloads share the panel uplink and can all hit the RPC timeout.
const upgradeAllParallel = 4

// locateAgentBinary is replaced in tests so a batch upgrade can run without
// a real release binary beside the test process.
var locateAgentBinary = findAgentBinary

type agentUpgradeError struct {
	status int
	msg    string
	code   string
}

func (e *agentUpgradeError) Error() string { return e.msg }

func failUpgrade(status int, msg, code string) error {
	if status == 0 {
		status = http.StatusBadRequest
	}
	return &agentUpgradeError{status: status, msg: msg, code: code}
}

type agentUpgradeRow struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	Code   string `json:"code,omitempty"`
}

func (s *Server) handleUpgradeAgent(w http.ResponseWriter, r *http.Request) {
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
	// Eligibility is checked synchronously (all local, fast) so a request
	// that can never work still fails with the precise reason. The slow
	// part — pushing the binary and waiting for the ack, up to the 3-minute
	// RPC timeout — runs in the background: v0.8.1 waited on the HTTP
	// request, any proxy on the access path cut the connection after
	// ~60s, and the UI reported 网络错误 for upgrades that had in fact
	// succeeded (see runUpgradeJob).
	prep, err := s.prepareAgentUpgrade(srv)
	if err != nil {
		writeUpgradeErr(w, err)
		return
	}
	u := userFromCtx(r.Context())
	actorID := u.ID
	go func() {
		if err := s.deliverAgentUpgrade(&actorID, srv, prep); err != nil {
			log.Printf("agent upgrade %s: %v", srv.Name, err)
		}
	}()
	jsonOK(w, map[string]any{"ok": true, "accepted": true, "version": version.Version})
}

func writeUpgradeErr(w http.ResponseWriter, err error) {
	op, ok := err.(*agentUpgradeError)
	if !ok {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if op.code != "" {
		jsonErrExtra(w, op.status, op.msg, map[string]any{"code": op.code})
		return
	}
	jsonErr(w, op.status, op.msg)
}

// preparedUpgrade carries everything deliverAgentUpgrade needs so the
// eligibility checks can run synchronously (fast, local) while the slow
// RPC runs wherever the caller wants it.
type preparedUpgrade struct {
	sum         string
	url         string
	fallbackURL string
}

// prepareAgentUpgrade runs the local eligibility checks for a remote
// upgrade: agent online and new enough, matching binary beside the panel,
// checksum computed. No network waits beyond reading a local file.
func (s *Server) prepareAgentUpgrade(srv *db.Server) (*preparedUpgrade, error) {
	osName, arch, ok := s.Hub.ConnMeta(srv.ID)
	if !ok {
		return nil, failUpgrade(http.StatusBadRequest, "Agent 不在线，无法远程升级", "offline")
	}
	if !version.CanRemoteUpgrade(srv.AgentVer) {
		return nil, failUpgrade(http.StatusBadRequest, "该 Agent 版本太旧，不支持远程升级。请复制安装命令在机器上执行一次", "agent_too_old")
	}
	if osName == "" {
		osName = srv.OS
	}
	if arch == "" {
		arch = srv.Arch
	}
	if osName == "" {
		osName = "linux"
	}
	arch = normalizeArch(arch)
	p := locateAgentBinary(osName, arch)
	if p == "" {
		return nil, failUpgrade(http.StatusBadRequest, "面板没有对应架构的 agent 二进制。请在面板机再执行 liking-upgrade，确认有 sha256: OK (liking-agent-linux-"+arch+")", "")
	}
	match, err := agentBinaryHasVersion(p, version.Version)
	if err != nil {
		return nil, failUpgrade(http.StatusInternalServerError, "读取 agent 失败", "")
	}
	if !match {
		return nil, failUpgrade(http.StatusBadRequest, "面板旁边的 agent 文件不是 "+version.Version+"。请在面板机再执行 liking-upgrade，确认有 sha256: OK (liking-agent-linux-"+arch+") 后再点一键升级", "")
	}
	sum, err := sha256Path(p)
	if err != nil {
		return nil, failUpgrade(http.StatusInternalServerError, "计算校验失败", "")
	}
	return &preparedUpgrade{
		sum:         sum,
		url:         agentBinDownloadURL(osName, arch),
		fallbackURL: agentFallbackURL(arch),
	}, nil
}

// deliverAgentUpgrade pushes the binary and waits for the ack (up to the
// 3-minute RPC timeout while the agent downloads and swaps itself). It
// audits a successful upgrade.
func (s *Server) deliverAgentUpgrade(actorID *int64, srv *db.Server, prep *preparedUpgrade) error {
	raw, err := s.Hub.SendRPC(srv.ID, wsproto.TypeUpgrade, wsproto.Upgrade{
		Version:     version.Version,
		SHA256:      prep.sum,
		URL:         prep.url,
		FallbackURL: prep.fallbackURL,
	}, 3*time.Minute)
	if err != nil {
		return failUpgrade(http.StatusBadRequest, err.Error(), "")
	}
	var ack wsproto.UpgradeAck
	_ = json.Unmarshal(raw, &ack)
	if !ack.OK {
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			msg = "升级被拒绝"
		}
		return failUpgrade(http.StatusBadRequest, msg, "")
	}
	db.AddAudit(s.DB, actorID, "agent.upgrade", srv.Name+" -> "+version.Version)
	return nil
}

// upgradeOnlineAgent prepares and delivers in one call. The batch job
// uses it inside its own goroutines; the single-upgrade handler splits
// the two so it can answer before the slow delivery starts.
func (s *Server) upgradeOnlineAgent(actorID *int64, srv *db.Server) error {
	prep, err := s.prepareAgentUpgrade(srv)
	if err != nil {
		return err
	}
	return s.deliverAgentUpgrade(actorID, srv, prep)
}

// agentUpgradeJob is one batch upgrade run. v0.8.1 executed the whole
// batch inside the POST request: each agent can take up to the 3-minute
// RPC timeout (download + self-swap), four run in parallel, so a fleet
// routinely held the response for minutes. The panel's own HTTP server
// sets no WriteTimeout and the browser fetch has no timeout either, but
// the reverse proxies on the access path cut idle-looking responses at
// ~60s — the browser then reported 网络错误 while the handler, whose
// RPCs never watched the request context, finished every upgrade in the
// background. The job model removes the lie: the POST only accepts the
// work, the batch runs detached, and the UI polls the real outcome.
type agentUpgradeJob struct {
	ID         string
	StartedAt  int64 // unix seconds
	FinishedAt int64

	mu   sync.Mutex
	done bool
	rows []agentUpgradeRow
}

func (j *agentUpgradeJob) setRow(i int, row agentUpgradeRow) {
	j.mu.Lock()
	j.rows[i] = row
	j.mu.Unlock()
}

func (j *agentUpgradeJob) finish() {
	j.mu.Lock()
	j.done = true
	j.mu.Unlock()
	j.FinishedAt = time.Now().Unix()
}

func (j *agentUpgradeJob) isDone() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.done
}

// report snapshots the job in the shape the synchronous endpoint used to
// return, so the result UI renders live progress and the final tally
// identically. Pending/running rows count as neither upgraded nor failed.
func (j *agentUpgradeJob) report() map[string]any {
	j.mu.Lock()
	rows := make([]agentUpgradeRow, len(j.rows))
	copy(rows, j.rows)
	done := j.done
	j.mu.Unlock()
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].ID < rows[b].ID })
	upgraded, failed, skipped := 0, 0, 0
	for _, row := range rows {
		switch row.Status {
		case "upgraded":
			upgraded++
		case "failed":
			failed++
		case "skipped":
			skipped++
		}
	}
	return map[string]any{
		"ok":       true,
		"version":  version.Version,
		"upgraded": upgraded,
		"failed":   failed,
		"skipped":  skipped,
		"results":  rows,
		"done":     done,
	}
}

func (j *agentUpgradeJob) snapshot() map[string]any {
	return map[string]any{
		"job_id":      j.ID,
		"done":        j.isDone(),
		"started_at":  j.StartedAt,
		"finished_at": j.FinishedAt,
		"report":      j.report(),
	}
}

func (s *Server) handleUpgradeAgents(w http.ResponseWriter, r *http.Request) {
	list, err := db.ListServers(s.DB)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.reconcileOnline(list)
	rows := make([]agentUpgradeRow, len(list))
	var jobs []int
	for i, srv := range list {
		rows[i] = agentUpgradeRow{ID: srv.ID, Name: srv.Name, Status: "skipped"}
		switch {
		case srv.Online != 1:
			rows[i].Error = "离线"
			rows[i].Code = "offline"
		case !version.CanRemoteUpgrade(srv.AgentVer):
			rows[i].Error = "版本太旧，请用安装命令重装"
			rows[i].Code = "agent_too_old"
		case srv.AgentVer == version.Version:
			rows[i].Error = "已是当前版本"
			rows[i].Code = "current"
		default:
			rows[i].Status = "pending"
			jobs = append(jobs, i)
		}
	}
	u := userFromCtx(r.Context())

	s.upgMu.Lock()
	if s.upgJob != nil && !s.upgJob.isDone() {
		job := s.upgJob
		s.upgMu.Unlock()
		// A batch is already running; re-accepting would double-push the
		// same agents. Point the caller at the running job instead.
		jsonOK(w, map[string]any{"ok": true, "async": true, "running": true, "job_id": job.ID, "version": version.Version})
		return
	}
	job := &agentUpgradeJob{
		ID:        fmt.Sprintf("upg-%d", time.Now().UnixNano()),
		StartedAt: time.Now().Unix(),
		rows:      rows,
	}
	s.upgJob = job
	s.upgMu.Unlock()

	actorID := u.ID
	go s.runUpgradeJob(job, list, jobs, &actorID)
	jsonOK(w, map[string]any{"ok": true, "async": true, "job_id": job.ID, "version": version.Version, "total": len(jobs)})
}

func (s *Server) runUpgradeJob(job *agentUpgradeJob, list []*db.Server, jobs []int, actorID *int64) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, upgradeAllParallel)
	for _, i := range jobs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			srv := list[i]
			job.setRow(i, agentUpgradeRow{ID: srv.ID, Name: srv.Name, Status: "running"})
			row := agentUpgradeRow{ID: srv.ID, Name: srv.Name, Status: "upgraded"}
			if err := s.upgradeOnlineAgent(actorID, srv); err != nil {
				row.Status = "failed"
				row.Error = err.Error()
				if op, ok := err.(*agentUpgradeError); ok {
					row.Code = op.code
				}
			}
			job.setRow(i, row)
		}(i)
	}
	wg.Wait()
	job.finish()
}

func (s *Server) handleUpgradeAgentsStatus(w http.ResponseWriter, r *http.Request) {
	s.upgMu.Lock()
	job := s.upgJob
	s.upgMu.Unlock()
	if job == nil {
		jsonOK(w, map[string]any{"ok": true, "job": nil})
		return
	}
	jsonOK(w, map[string]any{"ok": true, "job": job.snapshot()})
}

func (s *Server) handleUninstallAgent(w http.ResponseWriter, r *http.Request) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	_ = decodeJSON(r, &req)
	if !req.Confirm {
		jsonErr(w, http.StatusBadRequest, "请确认卸载")
		return
	}
	srv, err := db.GetServer(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "服务器不存在")
		return
	}
	if !s.Hub.IsOnline(id) {
		jsonErr(w, http.StatusBadRequest, "Agent 不在线，无法远程卸载")
		return
	}
	if !version.CanRemoteUpgrade(srv.AgentVer) {
		jsonErrExtra(w, http.StatusBadRequest, "该 Agent 版本太旧，不支持远程卸载。请复制安装命令在机器上执行一次", map[string]any{"code": "agent_too_old"})
		return
	}
	raw, err := s.Hub.SendRPC(id, wsproto.TypeUninstall, map[string]any{}, 30*time.Second)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var ack wsproto.UninstallAck
	_ = json.Unmarshal(raw, &ack)
	if !ack.OK {
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			msg = "卸载被拒绝"
		}
		jsonErr(w, http.StatusBadRequest, msg)
		return
	}
	u := userFromCtx(r.Context())
	db.AddAudit(s.DB, &u.ID, "agent.uninstall", srv.Name)
	jsonOK(w, map[string]any{"ok": true})
}

func (s *Server) handlePushNft(w http.ResponseWriter, r *http.Request) {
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
	if !s.Hub.IsOnline(id) {
		jsonErr(w, http.StatusBadRequest, "Agent 不在线，无法安装 nftables")
		return
	}
	osName, _, _ := s.Hub.ConnMeta(id)
	if osName != "" && osName != "linux" {
		jsonErr(w, http.StatusBadRequest, "需要 Linux 才能安装 nftables")
		return
	}
	if !s.Hub.HasCap(id, wsproto.CapNFT) {
		jsonErrExtra(w, http.StatusBadRequest, "该 Agent 还不支持安装 nftables。请先一键升级 Agent。", map[string]any{"code": "agent_too_old"})
		return
	}
	raw, err := s.Hub.SendRPC(id, wsproto.TypeEnsureNFT, map[string]any{}, 3*time.Minute+30*time.Second)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var ack wsproto.EnsureNFTAck
	_ = json.Unmarshal(raw, &ack)
	if !ack.OK {
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			msg = "安装 nftables 失败"
		}
		jsonErr(w, http.StatusBadRequest, msg)
		return
	}
	u := userFromCtx(r.Context())
	db.AddAudit(s.DB, &u.ID, "agent.ensure_nft", srv.Name)
	out := map[string]any{"ok": true, "have": ack.Have}
	if err := s.pushServer(id); err != nil {
		out["apply_error"] = err.Error()
	}
	jsonOK(w, out)
}

func (s *Server) handleSyncTime(w http.ResponseWriter, r *http.Request) {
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
	if !s.Hub.IsOnline(id) {
		jsonErr(w, http.StatusBadRequest, "Agent 不在线，无法对齐时间")
		return
	}
	osName, _, _ := s.Hub.ConnMeta(id)
	if osName != "" && osName != "linux" {
		jsonErr(w, http.StatusBadRequest, "需要 Linux 才能对齐时间")
		return
	}
	if !s.Hub.HasCap(id, wsproto.CapTime) {
		jsonErrExtra(w, http.StatusBadRequest, "该 Agent 还不支持对齐时间。请先一键升级 Agent。", map[string]any{"code": "agent_too_old"})
		return
	}
	raw, err := s.Hub.SendRPC(id, wsproto.TypeSyncTime, map[string]any{}, 3*time.Minute+30*time.Second)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var ack wsproto.SyncTimeAck
	_ = json.Unmarshal(raw, &ack)
	if !ack.OK {
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			msg = "对齐时间失败"
		}
		jsonErr(w, http.StatusBadRequest, msg)
		return
	}
	s.Hub.NoteClock(id, ack.AfterMS, ack.NTP)
	u := userFromCtx(r.Context())
	db.AddAudit(s.DB, &u.ID, "agent.sync_time", srv.Name)
	jsonOK(w, map[string]any{
		"ok":       true,
		"skew_ms":  ack.SkewMS,
		"after_ms": ack.AfterMS,
		"stepped":  ack.Stepped,
		"ntp":      ack.NTP,
	})
}

func (s *Server) handleTuneBBR(w http.ResponseWriter, r *http.Request) {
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
		Profile string `json:"profile"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	profile := strings.TrimSpace(req.Profile)
	if profile != "bbr" && profile != "reset" {
		jsonErr(w, http.StatusBadRequest, "档位无效")
		return
	}
	if !s.Hub.IsOnline(id) {
		jsonErr(w, http.StatusBadRequest, "Agent 不在线，无法调整 TCP")
		return
	}
	osName, _, _ := s.Hub.ConnMeta(id)
	if osName != "" && osName != "linux" {
		jsonErr(w, http.StatusBadRequest, "需要 Linux 才能调整 TCP")
		return
	}
	if !s.Hub.HasCap(id, wsproto.CapBBR) {
		jsonErrExtra(w, http.StatusBadRequest, "该 Agent 还不支持开启 BBR。请先一键升级 Agent。", map[string]any{"code": "agent_too_old"})
		return
	}
	raw, err := s.Hub.SendRPC(id, wsproto.TypeTuneBBR, wsproto.TuneBBR{Profile: profile}, 30*time.Second)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var ack wsproto.TuneBBRAck
	_ = json.Unmarshal(raw, &ack)
	if !ack.OK {
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			msg = "调整 TCP 失败"
		}
		jsonErr(w, http.StatusBadRequest, msg)
		return
	}
	s.Hub.NoteTCP(id, ack.Congestion, ack.Qdisc)
	u := userFromCtx(r.Context())
	db.AddAudit(s.DB, &u.ID, "agent.tune_bbr", srv.Name+" "+profile)
	jsonOK(w, map[string]any{
		"ok":         true,
		"profile":    profile,
		"congestion": ack.Congestion,
		"qdisc":      ack.Qdisc,
		"changed":    ack.Changed,
		"assumed":    ack.Assumed,
	})
}

func (s *Server) handlePushWG(w http.ResponseWriter, r *http.Request) {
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
	if !s.Hub.IsOnline(id) {
		jsonErr(w, http.StatusBadRequest, "Agent 不在线，无法安装 WireGuard")
		return
	}
	osName, _, _ := s.Hub.ConnMeta(id)
	if osName != "" && osName != "linux" {
		jsonErr(w, http.StatusBadRequest, "需要 Linux 才能安装 WireGuard")
		return
	}
	if !s.Hub.HasCap(id, wsproto.CapWG) {
		jsonErrExtra(w, http.StatusBadRequest, "该 Agent 还不支持安装 WireGuard。请先一键升级 Agent。", map[string]any{"code": "agent_too_old"})
		return
	}
	raw, err := s.Hub.SendRPC(id, wsproto.TypeEnsureWG, map[string]any{}, 3*time.Minute+30*time.Second)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var ack wsproto.EnsureWGAck
	_ = json.Unmarshal(raw, &ack)
	if !ack.OK {
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			msg = "安装 WireGuard 失败"
		}
		jsonErr(w, http.StatusBadRequest, msg)
		return
	}
	u := userFromCtx(r.Context())
	db.AddAudit(s.DB, &u.ID, "agent.ensure_wg", srv.Name)
	out := map[string]any{"ok": true, "have": ack.Have}
	if err := s.pushServer(id); err != nil {
		out["apply_error"] = err.Error()
	}
	jsonOK(w, out)
}

func (s *Server) handleRemoveWG(w http.ResponseWriter, r *http.Request) {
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
	if !s.Hub.IsOnline(id) {
		jsonErr(w, http.StatusBadRequest, "Agent 不在线，无法卸载 WireGuard")
		return
	}
	osName, _, _ := s.Hub.ConnMeta(id)
	if osName != "" && osName != "linux" {
		jsonErr(w, http.StatusBadRequest, "需要 Linux 才能卸载 WireGuard")
		return
	}
	if !s.Hub.HasCap(id, wsproto.CapWGRemove) {
		jsonErrExtra(w, http.StatusBadRequest, "该 Agent 还不支持卸载 WireGuard。请先一键升级 Agent。", map[string]any{"code": "agent_too_old"})
		return
	}
	if msg := wgUninstallBlocked(s.DB, id); msg != "" {
		jsonErr(w, http.StatusBadRequest, msg)
		return
	}
	raw, err := s.Hub.SendRPC(id, wsproto.TypeRemoveWG, map[string]any{}, 3*time.Minute+30*time.Second)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var ack wsproto.RemoveWGAck
	if err := json.Unmarshal(raw, &ack); err != nil {
		jsonErr(w, http.StatusBadRequest, "卸载 WireGuard 失败")
		return
	}
	if ack.Cores != nil {
		_ = db.SetServerCores(s.DB, id, ack.Cores)
	}
	if !ack.OK {
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			msg = "卸载 WireGuard 失败"
		}
		jsonErr(w, http.StatusBadRequest, msg)
		return
	}
	u := userFromCtx(r.Context())
	db.AddAudit(s.DB, &u.ID, "agent.remove_wg", srv.Name)
	jsonOK(w, map[string]any{"ok": true, "have": ack.Have, "cores": ack.Cores})
}

func wgUninstallBlocked(d *sql.DB, serverID int64) string {
	ins, err := db.ListInbounds(d)
	if err != nil {
		return "无法确认节点占用"
	}
	local, exits := 0, 0
	for _, in := range ins {
		if in == nil || in.Profile != corecfg.ProfileWireGuard {
			continue
		}
		if in.ServerID == serverID {
			local++
			continue
		}
		if int64(corecfg.ParseSettings(in.Settings).Int("exit_server_id", 0)) == serverID {
			exits++
		}
	}
	if local > 0 {
		return fmt.Sprintf("还有 %d 个 WireGuard 节点在这台机器上，先删节点再卸载", local)
	}
	if exits > 0 {
		return fmt.Sprintf("这台机器还是 %d 条 WireGuard 的家宽出口，先改节点或删节点再卸载", exits)
	}
	return ""
}

func (s *Server) handleAllowPort(w http.ResponseWriter, r *http.Request) {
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
		Port  int    `json:"port"`
		Proto string `json:"proto"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	if req.Port < 1 || req.Port > 65535 {
		jsonErr(w, http.StatusBadRequest, "端口无效")
		return
	}
	proto := strings.ToLower(strings.TrimSpace(req.Proto))
	if proto == "" {
		proto = "both"
	}
	if proto != "tcp" && proto != "udp" && proto != "both" {
		jsonErr(w, http.StatusBadRequest, "协议只能是 tcp、udp 或 both")
		return
	}
	if !s.Hub.IsOnline(id) {
		jsonErr(w, http.StatusBadRequest, "Agent 不在线")
		return
	}
	osName, _, _ := s.Hub.ConnMeta(id)
	if osName != "" && osName != "linux" {
		jsonErr(w, http.StatusBadRequest, "需要 Linux")
		return
	}
	if !s.Hub.HasCap(id, wsproto.CapAllowPort) {
		jsonErrExtra(w, http.StatusBadRequest, "该 Agent 还不支持放行端口。请先一键升级。", map[string]any{"code": "agent_too_old"})
		return
	}
	raw, err := s.Hub.SendRPC(id, wsproto.TypeAllowPort, wsproto.AllowPort{Port: req.Port, Proto: proto}, 45*time.Second)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var ack wsproto.AllowPortAck
	_ = json.Unmarshal(raw, &ack)
	if !ack.OK {
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			msg = "放行失败"
		}
		jsonErr(w, http.StatusBadRequest, msg)
		return
	}
	u := userFromCtx(r.Context())
	db.AddAudit(s.DB, &u.ID, "agent.allow_port", fmt.Sprintf("%s %d/%s %s", srv.Name, req.Port, proto, ack.How))
	jsonOK(w, map[string]any{"ok": true, "port": req.Port, "how": ack.How})
}

func (s *Server) handlePushCore(w http.ResponseWriter, r *http.Request) {
	s.handleCoreOp(w, r, wsproto.TypeEnsureCore, "推送")
}

func (s *Server) handleRemoveCore(w http.ResponseWriter, r *http.Request) {
	s.handleCoreOp(w, r, wsproto.TypeRemoveCore, "卸载")
}

func (s *Server) handleCoreOp(w http.ResponseWriter, r *http.Request, typ, verb string) {
	id, err := chiID(r, "id")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "无效 ID")
		return
	}
	var req struct {
		Core string `json:"core"`
	}
	if err := decodeJSON(r, &req); err != nil {
		jsonErr(w, http.StatusBadRequest, "无效请求")
		return
	}
	core := corecfg.NormalizeCore(req.Core)
	if !corecfg.KnownCore(core) {
		jsonErr(w, http.StatusBadRequest, "未知内核")
		return
	}
	srv, err := db.GetServer(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "服务器不存在")
		return
	}
	if !s.Hub.IsOnline(id) {
		jsonErr(w, http.StatusBadRequest, "Agent 不在线，无法"+verb+"核心")
		return
	}
	if !s.Hub.HasCap(id, wsproto.CapCores) {
		jsonErrExtra(w, http.StatusBadRequest, "该 Agent 还不支持推送/卸载核心。请先一键升级 Agent。", map[string]any{"code": "agent_too_old"})
		return
	}
	if typ == wsproto.TypeRemoveCore {
		ins, err := db.ListInboundsByServer(s.DB, id)
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		n := 0
		for _, in := range ins {
			if corecfg.NormalizeCore(in.Core) == core {
				n++
			}
		}
		if n > 0 {
			jsonErr(w, http.StatusBadRequest, fmt.Sprintf("还有 %d 个节点在用这个核心，先删节点或改协议再卸载", n))
			return
		}
	}
	timeout := 3 * time.Minute
	if typ == wsproto.TypeRemoveCore {
		timeout = 30 * time.Second
	}
	raw, err := s.Hub.SendRPC(id, typ, wsproto.CoreOp{Core: core}, timeout)
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var ack wsproto.CoreOpAck
	_ = json.Unmarshal(raw, &ack)
	if len(ack.Cores) > 0 {
		_ = db.SetServerCores(s.DB, id, ack.Cores)
	}
	if !ack.OK {
		msg := strings.TrimSpace(ack.Error)
		if msg == "" {
			msg = verb + "被拒绝"
		}
		jsonErr(w, http.StatusBadRequest, msg)
		return
	}
	u := userFromCtx(r.Context())
	db.AddAudit(s.DB, &u.ID, "agent."+typ, srv.Name+" "+core)
	jsonOK(w, map[string]any{"ok": true, "core": core, "cores": ack.Cores})
}

func (s *Server) handleRotateToken(w http.ResponseWriter, r *http.Request) {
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
	tok, err := db.RotateServerToken(s.DB, id)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Hub.Drop(id)
	srv.Token = tok
	u := userFromCtx(r.Context())
	db.AddAudit(s.DB, &u.ID, "server.rotate_token", srv.Name)
	jsonOK(w, s.installFields(r, srv, map[string]any{"token": tok, "command": s.installCmd(r, srv)}))
}

func sha256Path(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return sha256File(f)
}
