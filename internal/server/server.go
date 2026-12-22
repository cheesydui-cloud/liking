package server

import (
	"database/sql"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"liking/internal/db"
	"liking/internal/installscript"
	"liking/internal/version"
)

type Server struct {
	DB           *sql.DB
	Hub          *Hub
	DataDir      string
	TLSActive    bool
	loginLimiter *loginLimiter
	// tgCodeMu guards the lazily built Telegram code-attempt
	// limiter (weekly scan 2026-12-21 S-01); tests construct Server
	// literals without the constructor, so it cannot live there.
	tgCodeMu      sync.Mutex
	tgCodeLimiter *loginLimiter
	// tgGuessSeen dedupes counted wrong bind-code guesses per
	// (chat, guess) inside a code's TTL (S-01).
	tgGuessMu    sync.Mutex
	tgGuessSeen  map[string]time.Time
	stop         chan struct{}
	stopOnce     sync.Once
	pushMu       sync.Map // int64 -> *sync.Mutex
	pushForce    sync.Map // int64 -> struct{}{}, reconnect must push even if rev matches
	kickMu       sync.Mutex
	kickWant     map[int64]bool
	kickRun      map[int64]bool
	acmeMu       sync.Mutex
	backupMu     sync.Mutex
	metricsMu    sync.Mutex // stage-3 per-minute metrics throttle
	metricsMin   map[int64]int64
	probeBufMu   sync.Mutex // v0.11.0 #20: scheduler-round probe sample buffer
	probeBuf     []db.ProbeSample
	probeBatch   bool
	pipelineHour int64 // last hour CleanupPipeline ran for

	upgMu  sync.Mutex // latest batch agent-upgrade job (v0.8.2 async upgrades)
	upgJob *agentUpgradeJob

	probeTodosMu    sync.Mutex // O-N2 probeTodos result cache
	probeTodosAt    time.Time
	probeTodosCache []dashTodo
	tsSync          tsState    // v0.15.0 Tailscale sync round outcome
	tsSyncMu        sync.Mutex // weekly scan 2026-12-21: serialize sync rounds (ticker vs settings-save trigger)
	// tsRegMu serializes device registrations end to end (count →
	// approve → refresh). Without it, concurrent registrations for
	// one user all pass the device-limit count check before any of
	// them lands (Grok audit 2026-12-22). Registration is a rare,
	// human-paced action, so one global lock is the right grain.
	tsRegMu    sync.Mutex
	kidsSyncMu sync.Mutex // weekly scan 2026-12-21: serialize kids snapshot fetches
	tgKBClear  sync.Mutex
	certCache  panelCertCache
	CFAPI      string // test override for Cloudflare API base URL
}

func New(d *sql.DB) (*Server, error) {
	if err := db.MarkAllServersOffline(d); err != nil {
		log.Printf("server: MarkAllServersOffline: %v", err)
	}
	hub := NewHub(d)
	s := &Server{
		DB:           d,
		Hub:          hub,
		DataDir:      db.FileDir(d),
		loginLimiter: newLoginLimiter(),
		stop:         make(chan struct{}),
		kickWant:     map[int64]bool{},
		kickRun:      map[int64]bool{},
	}
	if tz, _ := db.GetSetting(d, "timezone"); strings.TrimSpace(tz) == "" {
		_ = db.SetSetting(d, "timezone", db.DefaultTimezone)
	}
	// 管理员密码不留明文。普通用户的密码留给复制名片。
	_, _ = d.Exec(`UPDATE users SET password_plain='' WHERE role='admin' AND COALESCE(password_plain,'') != ''`)
	hub.OnTrafficUpdate = func(userID int64) {
		u, err := db.GetUser(d, userID)
		if err != nil {
			return
		}
		// v0.11.0 #6: cheap fail-safe precheck. UserNeedsProvision can
		// only be true when access is NOT ok (an enabled client that
		// must come down); when the freshly loaded user is certainly
		// access-ok, the full check (~7 queries) is skipped. Anything
		// uncertain falls through to the full check.
		if db.UserAccessCertainlyOK(u) {
			return
		}
		need, err := db.UserNeedsProvision(d, u)
		if err != nil || !need {
			return
		}
		s.provisionAndSyncUser(u)
	}
	hub.OnMetrics = s.noteServerMetric
	// Stage-3 retention: roll up + prune once at startup; backupLoop
	// re-runs it when the hour rolls over. Best-effort side channel.
	go func() {
		if err := db.CleanupPipeline(d); err != nil {
			log.Printf("server: pipeline cleanup: %v", err)
		}
	}()
	hub.Redispatch = func(ids []int64) {
		for _, id := range ids {
			if id == 0 {
				continue
			}
			s.pushForce.Store(id, struct{}{})
		}
		s.syncServers(ids...)
	}
	go s.enforceLoop()
	go s.certRenewLoop()
	go s.backupLoop()
	go s.telegramPollLoop()
	go s.telegramScanLoop()
	go s.probeSchedulerLoop()
	go s.kidsSyncLoop()
	go s.tsSyncLoop()
	return s, nil
}

func (s *Server) Close() {
	s.stopOnce.Do(func() { close(s.stop) })
	s.Hub.Close()
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(bodyReadDeadline)
	r.Use(middleware.Recoverer)
	r.Use(gzipMiddleware)
	r.Use(trustedForwarded)
	r.Use(secureHeaders)

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		jsonOK(w, map[string]any{"ok": true, "version": version.Version, "started": panelBootedAt.Unix()})
	})
	r.Get("/v1/agents", s.Hub.ServeWS)
	r.Get("/v1/install-agent", s.handleInstallAgent)
	r.Get("/v1/agent-bin", s.handleAgentBin)
	r.Head("/v1/agent-bin", s.handleAgentBin)

	r.Get("/api/branding", s.handleBranding)
	r.With(s.csrf).Post("/api/login", s.handleLogin)
	r.Get("/api/sub/{token}", s.handleSub)
	r.Get("/api/sub/{token}/{fmt}", s.handleSub)

	r.Group(func(r chi.Router) {
		r.Use(s.csrf)
		r.Use(s.requireAPIAuth)
		r.Post("/api/logout", s.handleLogout)
		r.Get("/api/me", s.handleMe)
		r.Put("/api/me", s.handleProfile)
		r.Post("/api/me/rotate-sub", s.handleRotateMeSub)
		r.Get("/api/me/traffic", s.handleMeTraffic)
		r.Get("/api/me/nodes", s.handleMeNodes)
		r.Put("/api/me/nodes/{id}/dial-host", s.handleMeSetDialHost)
		r.Put("/api/me/starred", s.handleMeStarred)
		r.Get("/api/me/selfuse", s.handleSelfuseGet)
		r.Post("/api/me/selfuse/enable", s.handleSelfuseEnable)
		r.Put("/api/me/selfuse/list", s.handleSelfusePutList)
		r.Post("/api/me/selfuse/kids-sync", s.handleSelfuseKidsSync)
		r.Get("/api/me/forwards", s.handleListMyForwards)
		r.Post("/api/me/forwards", s.handleCreateMyForward)
		r.Post("/api/me/forwards/{id}/probe", s.handleProbeMyForward)
		r.Put("/api/me/forwards/{id}", s.handleUpdateMyForward)
		r.Delete("/api/me/forwards/{id}", s.handleDeleteMyForward)
		r.Post("/api/password", s.handlePassword)
		r.Post("/api/totp/begin", s.handleTOTPBegin)
		r.Post("/api/totp/enable", s.handleTOTPEnable)
		r.Post("/api/totp/disable", s.handleTOTPDisable)
		r.Get("/api/me/telegram", s.handleTGMe)
		r.Post("/api/me/telegram/bind", s.handleTGBindCode)
		r.Delete("/api/me/telegram", s.handleTGUnbind)
		r.Get("/api/me/tailscale", s.handleMeTailscale)
		r.Post("/api/me/tailscale/desktop-key", s.handleMeTSDesktopKey)
		r.Post("/api/me/tailscale/desktop-key/reset", s.handleMeTSResetDesktopKey)
		r.Post("/api/me/tailscale/register", s.handleMeTSRegister)
		r.Put("/api/me/tailscale/devices/{id}", s.handleMeTSRenameDevice)
		r.Delete("/api/me/tailscale/devices/{id}", s.handleMeTSDeleteDevice)

		r.Group(func(r chi.Router) {
			r.Use(s.requireAdmin)
			r.Get("/api/dashboard", s.handleDashboard)
			r.Get("/api/alert-count", s.handleAlertCount)
			r.Post("/api/todos/dismiss", s.handleDismissTodo)
			r.Post("/api/todos/restore", s.handleRestoreTodo)
			r.Get("/api/todos/dismissals", s.handleListTodoDismissals)
			r.Get("/api/traffic", s.handleTraffic)
			r.Get("/api/traffic.csv", s.handleTrafficCSV)
			r.Get("/api/traffic/month", s.handleTrafficMonth)
			r.Get("/api/profiles", s.handleProfiles)

			r.Get("/api/transit-availability", s.handleTransitAvailability)
			r.Get("/api/transit-status", s.handleTransitStatus)
			r.Get("/api/node-status", s.handleNodeStatus)
			r.Get("/api/servers/metrics", s.handleServersMetrics)
			r.Get("/api/servers", s.handleListServers)
			r.Post("/api/servers", s.handleCreateServer)
			r.Put("/api/servers/{id}", s.handleUpdateServer)
			r.Delete("/api/servers/{id}", s.handleDeleteServer)
			r.Post("/api/servers/{id}/sync", s.handleSyncServer)
			r.Post("/api/servers/sync-all", s.handleSyncAllServers)
			r.Get("/api/servers/{id}/install", s.handleServerInstall)
			r.Post("/api/servers/upgrade-agents", s.handleUpgradeAgents)
			r.Get("/api/servers/upgrade-agents/status", s.handleUpgradeAgentsStatus)
			r.Post("/api/servers/{id}/upgrade-agent", s.handleUpgradeAgent)
			r.Post("/api/servers/{id}/uninstall-agent", s.handleUninstallAgent)
			r.Post("/api/servers/{id}/push-core", s.handlePushCore)
			r.Post("/api/servers/{id}/remove-core", s.handleRemoveCore)
			r.Post("/api/servers/{id}/push-nft", s.handlePushNft)
			r.Post("/api/servers/{id}/push-wg", s.handlePushWG)
			r.Post("/api/servers/{id}/remove-wg", s.handleRemoveWG)
			r.Post("/api/servers/{id}/allow-port", s.handleAllowPort)
			r.Post("/api/servers/{id}/sync-time", s.handleSyncTime)
			r.Post("/api/servers/{id}/tune-bbr", s.handleTuneBBR)
			r.Post("/api/servers/{id}/rotate-token", s.handleRotateToken)
			r.Post("/api/servers/{id}/dest-probe", s.handleDestProbe)
			r.Post("/api/servers/{id}/reach", s.handleServerReach)
			r.Get("/api/servers/{id}/cf-domains", s.handleServerCFDomains)
			r.Get("/api/cf-domains", s.handleCFDomains)

			r.Get("/api/traffic-forwards", s.handleListTrafficForwards)
			r.Post("/api/traffic-forwards", s.handleCreateTrafficForward)
			r.Put("/api/traffic-forwards/{id}", s.handleUpdateTrafficForward)
			r.Delete("/api/traffic-forwards/{id}", s.handleDeleteTrafficForward)
			r.Post("/api/traffic-forwards/{id}/hop-probe", s.handleTrafficHopProbe)

			r.Get("/api/inbounds", s.handleListInbounds)
			r.Post("/api/inbounds", s.handleCreateInbound)
			r.Get("/api/inbounds/{id}", s.handleGetInbound)
			r.Get("/api/inbounds/{id}/share", s.handleInboundShare)
			r.Post("/api/inbounds/{id}/probe", s.handleInboundProbe)
			r.Post("/api/inbounds/{id}/hop-probe", s.handleInboundHopProbe)
			r.Post("/api/inbounds/{id}/listen-probe", s.handleListenProbe)
			r.Put("/api/inbounds/{id}", s.handleUpdateInbound)
			r.Delete("/api/inbounds/{id}", s.handleDeleteInbound)
			r.Post("/api/parse-uri", s.handleParseURI)
			r.Post("/api/probe", s.handleProbe)

			r.Get("/api/users", s.handleListUsers)
			r.Post("/api/users", s.handleCreateUser)
			r.Post("/api/users/bulk", s.handleBulkUsers)
			r.Post("/api/users/batch", s.handleBatchUsers)
			r.Put("/api/users/{id}", s.handleUpdateUser)
			r.Delete("/api/users/{id}", s.handleDeleteUser)
			r.Get("/api/users/{id}/traffic", s.handleUserTraffic)
			r.Get("/api/users/{id}/nodes", s.handleUserNodes)
			r.Put("/api/users/{id}/wg-dial-host", s.handleAdminSetUserDialHost)
			r.Post("/api/users/{id}/tailscale/register", s.handleAdminTSRegister)
			r.Get("/api/tailscale/status", s.handleTSStatus)
			r.Post("/api/users/{id}/reset-traffic", s.handleResetTraffic)
			r.Post("/api/users/{id}/used-traffic", s.handleSetUserTraffic)
			r.Post("/api/users/{id}/rotate-sub", s.handleRotateSub)
			r.Post("/api/users/{id}/kick", s.handleKickUser)
			r.Get("/api/users/{id}/card", s.handleUserCard)
			r.Post("/api/users/{id}/password", s.handleSetUserPassword)
			r.Post("/api/users/{id}/remember-password", s.handleRememberPassword)
			r.Post("/api/users/{id}/forget-password", s.handleForgetPassword)

			r.Get("/api/packages", s.handleListPackages)
			r.Post("/api/packages", s.handleCreatePackage)
			r.Get("/api/packages/{id}/nodes", s.handlePackageNodes)
			r.Put("/api/packages/{id}", s.handleUpdatePackage)
			r.Delete("/api/packages/{id}", s.handleDeletePackage)

			r.Get("/api/certs", s.handleListCerts)
			r.Get("/api/certs/{id}", s.handleGetCert)
			r.Post("/api/certs", s.handleCreateCert)
			r.Post("/api/certs/selfsign", s.handleSelfSignCert)
			r.Post("/api/certs/acme", s.handleIssueACME)
			r.Post("/api/certs/{id}/renew", s.handleRenewCert)
			r.Put("/api/certs/{id}", s.handleUpdateCert)
			r.Delete("/api/certs/{id}", s.handleDeleteCert)

			r.Put("/api/card-order", s.handleCardOrder)
			r.Get("/api/settings", s.handleGetSettings)
			r.Put("/api/settings", s.handlePutSettings)
			r.Post("/api/settings/headscale/check", s.handleHeadscaleCheck)
			r.Post("/api/settings/telegram/test", s.handleTGTest)
			r.Post("/api/settings/telegram/link", s.handleTGAdminLink)
			r.Get("/api/panel/upgrade", s.handlePanelUpgradeInfo)
			r.Post("/api/panel/upgrade", s.handlePanelUpgrade)
			r.Post("/api/backup", s.handleBackupDownload)
			r.Get("/api/backup/summary", s.handleBackupSummary)
			r.Post("/api/backup/preview", s.handleBackupPreview)
			r.Post("/api/backup/restore", s.handleBackupRestore)
			r.Get("/api/audit", s.handleAudit)
			r.Get("/api/sessions", s.handleSessions)
		})
	})

	r.NotFound(spaHandler().ServeHTTP)
	return r
}

func bodyReadDeadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		ctl := http.NewResponseController(w)
		_ = ctl.SetReadDeadline(time.Now().Add(2 * time.Minute))
		defer ctl.SetReadDeadline(time.Time{})
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleBranding(w http.ResponseWriter, r *http.Request) {
	name, _ := db.GetSetting(s.DB, "panel_name")
	if name == "" {
		name = "liking"
	}
	announce, _ := db.GetSetting(s.DB, "announce")
	jsonOK(w, map[string]any{"panel_name": name, "version": version.Version, "announce": announce})
}

func (s *Server) handleInstallAgent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	body := strings.ReplaceAll(installscript.AgentInstall, "__LIKING_PANEL_URL__", shellQuote(panelURL(s.DB, r)))
	body = strings.ReplaceAll(body, "__LIKING_VERSION__", version.Version)
	_, _ = w.Write([]byte(body))
}

func panelURL(d *sql.DB, r *http.Request) string {
	if v, _ := db.GetSetting(d, "panel_url"); v != "" {
		if normalized, err := normalizePanelURL(v); err == nil && normalized != "" {
			return normalized
		}
	}
	scheme := "http"
	if isSecureRequest(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}
