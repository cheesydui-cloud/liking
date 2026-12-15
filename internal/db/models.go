package db

type User struct {
	ID                 int64    `json:"id"`
	Username           string   `json:"username"`
	PasswordHash       string   `json:"-"`
	PasswordPlain      string   `json:"-"`
	Role               string   `json:"role"`
	Remark             string   `json:"remark"`
	Enabled            bool     `json:"enabled"`
	ExpiresAt          int64    `json:"expires_at"`
	TrafficLimit       *int64   `json:"traffic_limit"`
	UsedUp             int64    `json:"used_up"`
	UsedDown           int64    `json:"used_down"`
	CycleStart         int64    `json:"cycle_start"`
	SubToken           string   `json:"sub_token"`
	CreatedAt          int64    `json:"created_at"`
	PackageID          *int64   `json:"package_id,omitempty"`
	PackageName        string   `json:"package_name,omitempty"`
	// PackageGuide is the bound package's user-visible guide, filled by
	// attachPackage. It is delivery content for this user (portal), not
	// an admin field.
	PackageGuide string `json:"package_guide,omitempty"`
	PkgExpires         int64    `json:"package_expires_at,omitempty"`
	TrafficCap         int64    `json:"traffic_cap,omitempty"`
	BilledBytes        int64    `json:"billed_bytes"`
	Direction          string   `json:"direction,omitempty"`
	TOTPEnabled        bool     `json:"totp_enabled"`
	TOTPSecret         string   `json:"-"`
	TrafficResetDay    int      `json:"traffic_reset_day"`
	QuotaRatio         int      `json:"quota_ratio,omitempty"`
	SpeedLimit         int64    `json:"speed_limit"` // KB/s; 0 = unlimited; 1 Mbps = 125
	NetUpBps           int64    `json:"net_up_bps"`
	NetDownBps         int64    `json:"net_down_bps"`
	SubRulePreset      string   `json:"sub_rule_preset"`
	SubRuleCategories  []string `json:"sub_rule_categories"`
	SiteDenyCategories []string `json:"site_deny_categories"`
	SiteDenyDomains    []string `json:"site_deny_domains"`
	SiteFilterMode     string   `json:"site_filter_mode"`
	AllowIPs           []string `json:"allow_ips"`
	Transit            bool     `json:"transit,omitempty"`
	// LastActiveDay is the newest traffic_daily day (YYYY-MM-DD) for this
	// user. It is only filled by the admin user list; nil marshals as null.
	LastActiveDay *string `json:"last_active_day"`
	// Daily7 is this user's per-day traffic over the last 7 days, filled by
	// the admin user list from traffic_daily (same source as LastActiveDay).
	Daily7 []TrafficPoint `json:"daily7,omitempty"`
}

type Server struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	PublicHost   string `json:"public_host"`
	Token        string `json:"token,omitempty"`
	Online       int    `json:"online"`
	LastSeen     int64  `json:"last_seen"`
	AgentVer     string `json:"agent_ver"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	ConnectIP    string `json:"connect_ip"`
	ConfigRev    string `json:"config_rev"`
	LastError    string `json:"last_error"`
	LastErrorAt  int64  `json:"last_error_at"`
	Cores        string `json:"cores"`
	CreatedAt    int64  `json:"created_at"`
	TrafficLimit int64  `json:"traffic_limit"`
	UsedUp       int64  `json:"used_up"`
	UsedDown     int64  `json:"used_down"`
	NetUpBps     int64  `json:"net_up_bps"`
	NetDownBps   int64  `json:"net_down_bps"`
	// Live is true when the hub holds a live-rate sample for this
	// server right now (filled by decorateServers). Without it the UI
	// must show "—" for the rate instead of a fake 0 B/s.
	Live bool `json:"live,omitempty"`
	// UserCount is the number of distinct non-admin users bound to a
	// package that includes this server (filled by decorateServers
	// from one aggregate query; see ServerUserCounts).
	UserCount       int64  `json:"user_count"`
	DiskFree        int64  `json:"disk_free,omitempty"`
	DiskTotal       int64  `json:"disk_total,omitempty"`
	MemAvail        int64  `json:"mem_avail,omitempty"`
	MemTotal        int64  `json:"mem_total,omitempty"`
	LoadMilli       int64  `json:"load_milli,omitempty"`
	Conns           int    `json:"conns,omitempty"`
	CoresRunning    string `json:"cores_running,omitempty"`
	OverQuota       bool   `json:"over_quota,omitempty"`
	NeedsUpgrade    bool   `json:"needs_upgrade,omitempty"`
	NeedsReinstall  bool   `json:"needs_reinstall,omitempty"`
	PortMin         int    `json:"port_min"`
	PortMax         int    `json:"port_max"`
	ExpiresAt       int64  `json:"expires_at"`
	TrafficResetDay int    `json:"traffic_reset_day"`
	DisableIPv6     bool   `json:"disable_ipv6"`
	CanPushCores    bool   `json:"can_push_cores,omitempty"`
	CanPushNft      bool   `json:"can_push_nft,omitempty"`
	CanPushWG       bool   `json:"can_push_wg,omitempty"`
	CanRemoveWG     bool   `json:"can_remove_wg,omitempty"`
	CanAllowPort    bool   `json:"can_allow_port,omitempty"`
	CanForward      bool   `json:"can_forward,omitempty"`
	CanSyncTime     bool   `json:"can_sync_time,omitempty"`
	CanTuneBBR      bool   `json:"can_tune_bbr,omitempty"`
	HasTCP          bool   `json:"has_tcp,omitempty"`
	Congestion      string `json:"congestion,omitempty"`
	Qdisc           string `json:"qdisc,omitempty"`
	HasClock        bool   `json:"has_clock,omitempty"`
	ClockSkewMS     int64  `json:"clock_skew_ms,omitempty"`
	NTPSynced       bool   `json:"ntp_synced,omitempty"`
	// RegionAuto is the country code detected offline from the instance's
	// public IP and cached in the DB. RegionManual is the admin override;
	// auto-detection never touches it. RegionEffective is what the UI
	// should show: manual when set, otherwise auto. All are ISO 3166-1
	// alpha-2 codes; empty means unknown / automatic.
	RegionAuto      string `json:"region_auto"`
	RegionManual    string `json:"region_manual"`
	RegionEffective string `json:"region_effective"`
	// CPU fields come from the agent's stats frames. HasCPU is false for
	// old agents that never report them; the values are then absent, not
	// faked as zero load.
	HasCPU     bool           `json:"has_cpu,omitempty"`
	CPUPercent float64        `json:"cpu_percent,omitempty"`
	CPUCores   int            `json:"cpu_cores,omitempty"`
	UptimeSec  int64          `json:"uptime_sec,omitempty"`
	Daily7     []TrafficPoint `json:"daily7,omitempty"`
}

type Certificate struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	CertPEM   string `json:"cert_pem,omitempty"`
	KeyPEM    string `json:"key_pem,omitempty"`
	Domains   string `json:"domains"`
	Source    string `json:"source"`
	ExpiresAt int64  `json:"expires_at"`
	AcmeEmail string `json:"acme_email,omitempty"`
	LastError string `json:"last_error,omitempty"`
	AutoRenew bool   `json:"auto_renew"`
}

const ResetModeAnniversary = "anniversary"

type Package struct {
	ID                 int64     `json:"id"`
	Name               string    `json:"name"`
	TrafficBytes       int64     `json:"traffic_bytes"`
	CycleDays          int       `json:"cycle_days"`
	ResetDay           int       `json:"reset_day"`
	ResetMode          string    `json:"reset_mode"`
	Direction          string    `json:"direction"`
	CreatedAt          int64     `json:"created_at"`
	InboundIDs         []int64   `json:"inbound_ids,omitempty"`
	Multipliers        []float64 `json:"multipliers,omitempty"`
	TransitIDs         []int64   `json:"transit_ids,omitempty"`
	ForwardIDs         []int64   `json:"forward_ids,omitempty"`
	ServerIDs          []int64   `json:"server_ids"`
	SpeedLimit         int64     `json:"speed_limit"` // KB/s; 0 = unlimited; 1 Mbps = 125
	SubRulePreset      string    `json:"sub_rule_preset"`
	SubRuleCategories  []string  `json:"sub_rule_categories"`
	SiteDenyCategories []string  `json:"site_deny_categories"`
	SiteDenyDomains    []string  `json:"site_deny_domains"`
	SiteFilterMode     string    `json:"site_filter_mode"`
	LeakProtect        bool      `json:"leak_protect"`
	Remark             string    `json:"remark"`
	PriceCents         int64     `json:"price_cents"` // 套餐售价（分）；0 = 未设置价格
	// UserGuide is user-visible usage instructions (portal + .conf header).
	// Unlike Remark (admin-only, never user-facing), this text is written
	// for the package's users and is delivered to them.
	UserGuide string `json:"user_guide"`
}

type Inbound struct {
	ID             int64  `json:"id"`
	ServerID       int64  `json:"server_id"`
	Name           string `json:"name"`
	Profile        string `json:"profile"`
	Protocol       string `json:"protocol"`
	Network        string `json:"network"`
	Security       string `json:"security"`
	Core           string `json:"core"`
	Listen         string `json:"listen"`
	Port           int    `json:"port"`
	Enabled        bool   `json:"enabled"`
	Settings       string `json:"settings"`
	CertID         *int64 `json:"cert_id"`
	LineKind       string `json:"line_kind"`
	ExitInboundID  *int64 `json:"exit_inbound_id"`
	ExitURI        string `json:"exit_uri"`
	RejectCN       bool   `json:"reject_cn"`
	OwnerUserID    int64  `json:"owner_user_id,omitempty"`
	EntryInboundID int64  `json:"entry_inbound_id,omitempty"`
	AuthHold       bool   `json:"auth_hold,omitempty"`
	CreatedAt      int64  `json:"created_at"`
	ServerName     string `json:"server_name,omitempty"`
	ServerHost     string `json:"server_host,omitempty"`
	ConnectIP      string `json:"connect_ip,omitempty"`
	ServerOnline   int    `json:"server_online,omitempty"`
	UsedUp         int64  `json:"used_up,omitempty"`
	UsedDown       int64  `json:"used_down,omitempty"`
}

type Client struct {
	ID        int64  `json:"id"`
	InboundID int64  `json:"inbound_id"`
	UserID    int64  `json:"user_id"`
	Email     string `json:"email"`
	UUID      string `json:"uuid"`
	Password  string `json:"password"`
	Username  string `json:"username"`
	Enabled   bool   `json:"enabled"`
	// WGDialHost is the per-user WireGuard endpoint override (host or
	// host:port) for users who relay through their own front machine.
	// Empty = the instance's public address. WireGuard clients only.
	WGDialHost string `json:"wg_dial_host"`
}

type Audit struct {
	ID     int64  `json:"id"`
	At     int64  `json:"at"`
	UserID *int64 `json:"user_id,omitempty"`
	Action string `json:"action"`
	Detail string `json:"detail"`
}
