package server

import (
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"liking/internal/db"
)

// Structured, read-only to-do aggregation for the v0.6.0 duty dashboard.
// Unlike dashboardAlerts (free-text bell alerts), each rule collapses all
// matching objects into ONE item with a count, a level (p0/p1/p2), up to
// three example names and a deep link. Nothing here writes to the DB.
//
// The stage-3 probe-persistence rules (transit-chain breaks, node
// latency degradation) live in pipeline.go (probeTodos) and are merged
// into the dashboard response there.

const (
	todoOfflineAfterSec     = 600        // instance offline >= 10 minutes
	todoClockSkewMS         = 30000      // |clock skew| >= 30s
	todoUserExpireSoonSec   = 7 * 86400  // user expires within 7 days
	todoServerExpireSoonSec = 30 * 86400 // instance expires within 30 days
	todoQuotaWarn           = 90         // user quota >= 90% (but < 100)
	todoMaxNames            = 3          // example names kept per item
	todoToInstances         = "/network?section=instances"
	todoToUsersExhausted    = "/users?filter=exhausted"
	todoToUsersExpiring     = "/users?filter=expiring"
	todoToUsersWarn         = "/users?filter=warn"
)

type dashTodo struct {
	Key   string   `json:"key"`
	Level string   `json:"level"` // "p0" | "p1" | "p2"
	Title string   `json:"title"`
	Count int      `json:"count"`
	Text  string   `json:"text"`
	To    string   `json:"to,omitempty"`
	Names []string `json:"names,omitempty"`
	// Fingerprint pins this item to the exact object set that matched
	// (rule key + sorted object ids). "Mark as handled" dismissals are
	// stored against it: the same set stays silenced, a new object
	// joining the rule changes the fingerprint and the item reappears.
	Fingerprint string `json:"fingerprint"`
}

// todoBucket accumulates one rule's matches before it becomes a dashTodo.
type todoBucket struct {
	key, level, title, to string
	textFmt               string // used with the final count
	count                 int
	names                 []string
	ids                   []int64
}

func (b *todoBucket) hit(name string, id int64) {
	b.count++
	b.ids = append(b.ids, id)
	if name != "" && len(b.names) < todoMaxNames {
		b.names = append(b.names, name)
	}
}

// todoFingerprint builds the dismissal fingerprint for one rule from
// its matching object ids (order-independent).
func todoFingerprint(key string, ids []int64) string {
	sorted := append([]int64(nil), ids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	parts := make([]string, len(sorted))
	for i, id := range sorted {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return key + "#" + strings.Join(parts, ",")
}

func (b *todoBucket) todo() (dashTodo, bool) {
	if b.count == 0 {
		return dashTodo{}, false
	}
	return dashTodo{
		Key:         b.key,
		Level:       b.level,
		Title:       b.title,
		Count:       b.count,
		Text:        fmt.Sprintf(b.textFmt, b.count),
		To:          b.to,
		Names:       b.names,
		Fingerprint: todoFingerprint(b.key, b.ids),
	}, true
}

// dashboardTodos aggregates servers/users into duty-dashboard to-dos.
//
// liveUsers restricts the P0 "user expired" rule to users that still have
// live connections: when liveUsers is non-nil, an expired user only counts
// if liveUsers[user.ID] is true. A nil liveUsers means "no live information
// available" and the rule falls back to counting every expired user.
func dashboardTodos(d *sql.DB, servers []*db.Server, users []*db.User, liveUsers map[int64]bool) []dashTodo {
	now := db.ClockNow(d)
	nowUnix := now.Unix()

	offline := &todoBucket{key: "server_offline", level: "p0", title: "实例离线", to: todoToInstances,
		textFmt: "%d 台实例离线超过 10 分钟"}
	expired := &todoBucket{key: "user_expired", level: "p0", title: "用户已到期", to: todoToUsersExhausted,
		textFmt: "%d 名用户已到期仍有连接"}
	if liveUsers == nil {
		expired.textFmt = "%d 名用户已到期"
	}
	quotaOut := &todoBucket{key: "user_quota_exhausted", level: "p0", title: "用户流量耗尽", to: todoToUsersExhausted,
		textFmt: "%d 名用户流量已耗尽"}

	expiring := &todoBucket{key: "user_expiring", level: "p1", title: "用户即将到期", to: todoToUsersExpiring,
		textFmt: "%d 名用户 7 天内到期"}
	quotaWarn := &todoBucket{key: "user_quota_warn", level: "p1", title: "用户流量将满", to: todoToUsersWarn,
		textFmt: "%d 名用户流量已用 90%% 以上"}
	clockSkew := &todoBucket{key: "server_clock_skew", level: "p1", title: "实例时钟偏移", to: todoToInstances,
		textFmt: "%d 台实例时钟偏移超过 30 秒"}
	upgrade := &todoBucket{key: "agent_upgrade", level: "p1", title: "Agent 可升级", to: todoToInstances,
		textFmt: "%d 台实例 Agent 可升级"}

	srvExpiring := &todoBucket{key: "server_expiring", level: "p2", title: "实例即将到期", to: todoToInstances,
		textFmt: "%d 台实例 30 天内到期"}
	notInstalled := &todoBucket{key: "server_not_installed", level: "p2", title: "实例未安装", to: todoToInstances,
		textFmt: "%d 台实例尚未安装"}

	for _, x := range servers {
		if x == nil {
			continue
		}
		if x.LastSeen == 0 {
			notInstalled.hit(x.Name, x.ID)
		} else if x.Online != 1 && nowUnix-x.LastSeen >= todoOfflineAfterSec {
			offline.hit(x.Name, x.ID)
		}
		if x.HasClock && (x.ClockSkewMS >= todoClockSkewMS || x.ClockSkewMS <= -todoClockSkewMS) {
			clockSkew.hit(x.Name, x.ID)
		}
		if x.NeedsUpgrade {
			upgrade.hit(x.Name, x.ID)
		}
		if x.ExpiresAt > nowUnix && x.ExpiresAt-nowUnix <= todoServerExpireSoonSec {
			srvExpiring.hit(x.Name, x.ID)
		}
	}

	for _, u := range users {
		if u == nil || u.Role == "admin" || !u.Enabled {
			continue
		}
		if u.QuotaRatio >= 100 {
			quotaOut.hit(u.Username, u.ID)
		} else if u.QuotaRatio >= todoQuotaWarn {
			quotaWarn.hit(u.Username, u.ID)
		}
		exp := soonerExpiry(u.ExpiresAt, u.PkgExpires)
		if exp > 0 {
			switch {
			case exp < nowUnix:
				if liveUsers == nil || liveUsers[u.ID] {
					expired.hit(u.Username, u.ID)
				}
			case exp-nowUnix <= todoUserExpireSoonSec:
				expiring.hit(u.Username, u.ID)
			}
		}
	}

	buckets := []*todoBucket{offline, expired, quotaOut, expiring, quotaWarn, clockSkew, upgrade, srvExpiring, notInstalled}
	out := make([]dashTodo, 0, len(buckets))
	for _, b := range buckets {
		if td, ok := b.todo(); ok {
			out = append(out, td)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := todoLevelRank(out[i].Level), todoLevelRank(out[j].Level)
		if ri != rj {
			return ri < rj
		}
		return out[i].Count > out[j].Count
	})
	return out
}

func todoLevelRank(level string) int {
	switch level {
	case "p0":
		return 0
	case "p1":
		return 1
	default:
		return 2
	}
}

// expiredLiveUsers returns the set of already-expired (enabled, non-admin)
// users that still have live traffic parts in the Hub, for the P0
// user_expired rule in dashboardTodos. It only queries the Hub for users
// that are actually expired, so the cost is one UserLiveParts call per
// expired user. A nil Hub yields nil, which dashboardTodos treats as
// "no live information" (no restriction).
func (s *Server) expiredLiveUsers(users []*db.User, nowUnix int64) map[int64]bool {
	if s.Hub == nil {
		return nil
	}
	live := map[int64]bool{}
	for _, u := range users {
		if u == nil || u.Role == "admin" || !u.Enabled {
			continue
		}
		exp := soonerExpiry(u.ExpiresAt, u.PkgExpires)
		if exp > 0 && exp < nowUnix && len(s.Hub.UserLiveParts(u.ID)) > 0 {
			live[u.ID] = true
		}
	}
	return live
}
