package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

func now() int64 { return time.Now().Unix() }

func RandomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Settings are read on hot paths (ClockNow/Timezone run inside traffic
// accounting, enforce and most requests) but written rarely, so reads go
// through a process-local cache (O-B5). SetSetting updates the cache
// entry it wrote; whole-table rewrites that bypass SetSetting (backup
// Import) must call InvalidateSettingsCache. Keyed by *sql.DB so
// independent databases (tests, reopened files) never share values.
var settingsCache = struct {
	sync.Mutex
	byDB map[*sql.DB]map[string]string
}{byDB: map[*sql.DB]map[string]string{}}

func cachedSetting(d *sql.DB, key string) (string, bool) {
	settingsCache.Lock()
	defer settingsCache.Unlock()
	m, ok := settingsCache.byDB[d]
	if !ok {
		return "", false
	}
	v, ok := m[key]
	return v, ok
}

func storeSettingCache(d *sql.DB, key, value string) {
	settingsCache.Lock()
	defer settingsCache.Unlock()
	m, ok := settingsCache.byDB[d]
	if !ok {
		m = map[string]string{}
		settingsCache.byDB[d] = m
	}
	m[key] = value
}

// InvalidateSettingsCache drops every cached setting for d. Call after
// any write path that replaces settings rows without going through
// SetSetting (backup restore).
func InvalidateSettingsCache(d *sql.DB) {
	settingsCache.Lock()
	defer settingsCache.Unlock()
	delete(settingsCache.byDB, d)
}

func GetSetting(d *sql.DB, key string) (string, error) {
	if v, ok := cachedSetting(d, key); ok {
		return v, nil
	}
	var v string
	err := d.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		storeSettingCache(d, key, "")
		return "", nil
	}
	if err != nil {
		return "", err
	}
	storeSettingCache(d, key, v)
	return v, nil
}

func SetSetting(d *sql.DB, key, value string) error {
	if _, err := d.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value); err != nil {
		return err
	}
	// Write-through: the new value (e.g. timezone) is visible to the very
	// next read in this process, no TTL lag.
	storeSettingCache(d, key, value)
	return nil
}

func SettingInt(d *sql.DB, key string, fallback int) int {
	v, _ := GetSetting(d, key)
	v = strings.TrimSpace(v)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func FileDir(d *sql.DB) string {
	rows, err := d.Query(`PRAGMA database_list`)
	if err != nil {
		return "data"
	}
	defer rows.Close()
	for rows.Next() {
		var seq int
		var name, file string
		if err := rows.Scan(&seq, &name, &file); err != nil {
			continue
		}
		if name != "main" {
			continue
		}
		file = strings.TrimSpace(file)
		if file == "" || strings.Contains(file, "mode=memory") {
			return "data"
		}
		return filepath.Dir(file)
	}
	return "data"
}

func CountUsers(d *sql.DB) (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func CreateUser(d *sql.DB, username, passwordHash, role, remark string) (*User, error) {
	tok, err := RandomHex(16)
	if err != nil {
		return nil, err
	}
	res, err := d.Exec(`INSERT INTO users(username,password_hash,role,remark,sub_token,created_at) VALUES(?,?,?,?,?,?)`,
		username, passwordHash, role, remark, tok, now())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return GetUser(d, id)
}

// NormalizeResetMode accepts anniversary, none, or empty. Anything else is rejected.
// Empty and none both store as "" so existing packages stay non-resetting.
func NormalizeResetMode(s string) (string, error) {
	switch strings.TrimSpace(s) {
	case "", "none":
		return "", nil
	case ResetModeAnniversary:
		return ResetModeAnniversary, nil
	default:
		return "", fmt.Errorf("清零方式无效")
	}
}

// CreateUserConfigured creates the user and optional package binding atomically.
// resetDay 1–31 is written onto the user. 0 leaves the column at its default.
// Callers set the day only for a new anniversary package; this does not rewrite existing users.
func CreateUserConfigured(d *sql.DB, username, passwordHash, passwordPlain, role, remark string, expiresAt int64, pkg *Package, resetDay int) (*User, error) {
	tok, err := RandomHex(16)
	if err != nil {
		return nil, err
	}
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	createdAt := now()
	cycleStart := int64(0)
	speedLimit := int64(0)
	subPreset := ""
	subCats := []string{}
	siteMode := ""
	denyCats := []string{}
	denyDomains := []string{}
	if pkg != nil {
		var exists int
		if err := tx.QueryRow(`SELECT 1 FROM packages WHERE id=?`, pkg.ID).Scan(&exists); err != nil {
			return nil, err
		}
		cycleStart = createdAt
		speedLimit = pkg.SpeedLimit
		subPreset = pkg.SubRulePreset
		subCats = pkg.SubRuleCategories
		siteMode = pkg.SiteFilterMode
		denyCats = pkg.SiteDenyCategories
		denyDomains = pkg.SiteDenyDomains
	}
	day := 0
	if resetDay >= 1 && resetDay <= 31 {
		day = resetDay
	}
	res, err := tx.Exec(`INSERT INTO users(
		username,password_hash,password_plain,role,remark,sub_token,created_at,expires_at,cycle_start,
		speed_limit,sub_rule_preset,sub_rule_categories,site_filter_mode,site_deny_categories,site_deny_domains,
		traffic_reset_day
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		username, passwordHash, passwordPlain, role, remark, tok, createdAt, expiresAt, cycleStart,
		speedLimit, subPreset, encodeStringSlice(subCats), siteMode, encodeStringSlice(denyCats), encodeStringSlice(denyDomains), day)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if pkg != nil {
		if _, err := tx.Exec(`INSERT INTO user_packages(user_id,package_id,bound_at,expires_at) VALUES(?,?,?,?)`, id, pkg.ID, createdAt, expiresAt); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return GetUser(d, id)
}

func GetUser(d *sql.DB, id int64) (*User, error) {
	u := &User{}
	var en int
	var tlim sql.NullInt64
	var totpEn int
	var catsRaw, denyCatsRaw, denyDomsRaw, allowRaw string
	err := d.QueryRow(`SELECT id,username,password_hash,role,remark,enabled,expires_at,traffic_limit,used_up,used_down,cycle_start,sub_token,created_at,totp_secret,totp_enabled,traffic_reset_day,password_plain,speed_limit,sub_rule_preset,sub_rule_categories,site_deny_categories,site_deny_domains,site_filter_mode,allow_ips FROM users WHERE id=?`, id).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.Remark, &en, &u.ExpiresAt, &tlim, &u.UsedUp, &u.UsedDown, &u.CycleStart, &u.SubToken, &u.CreatedAt, &u.TOTPSecret, &totpEn, &u.TrafficResetDay, &u.PasswordPlain, &u.SpeedLimit, &u.SubRulePreset, &catsRaw, &denyCatsRaw, &denyDomsRaw, &u.SiteFilterMode, &allowRaw)
	if err != nil {
		return nil, err
	}
	u.Enabled = en == 1
	u.TOTPEnabled = totpEn == 1
	if tlim.Valid {
		v := tlim.Int64
		u.TrafficLimit = &v
	}
	u.SubRuleCategories = decodeStringSlice(catsRaw)
	u.SiteDenyCategories = decodeStringSlice(denyCatsRaw)
	u.SiteDenyDomains = decodeStringSlice(denyDomsRaw)
	u.AllowIPs = decodeStringSlice(allowRaw)
	attachPackage(d, u)
	return u, nil
}

func GetUserByName(d *sql.DB, username string) (*User, error) {
	var id int64
	if err := d.QueryRow(`SELECT id FROM users WHERE username=?`, username).Scan(&id); err != nil {
		return nil, err
	}
	return GetUser(d, id)
}

func GetUserBySubToken(d *sql.DB, token string) (*User, error) {
	var id int64
	if err := d.QueryRow(`SELECT id FROM users WHERE sub_token=?`, token).Scan(&id); err != nil {
		return nil, err
	}
	return GetUser(d, id)
}

func attachPackage(d *sql.DB, u *User) {
	var pid int64
	var name string
	var exp int64
	var trafficBytes int64
	var direction string
	var guide string
	err := d.QueryRow(`SELECT p.id, p.name, p.traffic_bytes, p.direction, up.expires_at, p.user_guide FROM user_packages up JOIN packages p ON p.id=up.package_id WHERE up.user_id=?`, u.ID).
		Scan(&pid, &name, &trafficBytes, &direction, &exp, &guide)
	var pkg *Package
	if err == nil {
		u.PackageID = &pid
		u.PackageName = name
		u.PkgExpires = exp
		u.PackageGuide = guide
		pkg = &Package{ID: pid, Name: name, TrafficBytes: trafficBytes, Direction: direction}
	}
	applyUserBilling(u, pkg)
}

func applyUserBilling(u *User, pkg *Package) {
	if u == nil {
		return
	}
	if pkg != nil {
		u.Direction = pkg.Direction
	}
	u.TrafficCap = UserLimitBytes(u, pkg)
	u.BilledBytes = UserBilledBytes(u, pkg)
	u.QuotaRatio = quotaPercent(u.BilledBytes, u.TrafficCap)
}

func quotaPercent(used, cap int64) int {
	if cap <= 0 || used <= 0 {
		return 0
	}
	if used >= cap {
		return 100
	}
	if used > math.MaxInt64/100 {
		return 99
	}
	n := int(used * 100 / cap)
	if n > 100 {
		return 100
	}
	return n
}

func queryIDs(d *sql.DB, q string, args ...any) ([]int64, error) {
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

func ListUsers(d *sql.DB) ([]*User, error) {
	ids, err := queryIDs(d, `SELECT id FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	byID, err := UsersByIDs(d, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*User, 0, len(ids))
	for _, id := range ids {
		if u := byID[id]; u != nil {
			out = append(out, u)
		}
	}
	return out, nil
}

func UpdateUser(d *sql.DB, u *User) error {
	en := 0
	if u.Enabled {
		en = 1
	}
	_, err := d.Exec(`UPDATE users SET username=?, remark=?, enabled=?, expires_at=?, traffic_limit=?, traffic_reset_day=?, speed_limit=?, sub_rule_preset=?, sub_rule_categories=?, site_deny_categories=?, site_deny_domains=?, site_filter_mode=?, allow_ips=? WHERE id=?`,
		u.Username, u.Remark, en, u.ExpiresAt, u.TrafficLimit, u.TrafficResetDay, u.SpeedLimit, u.SubRulePreset, encodeStringSlice(u.SubRuleCategories), encodeStringSlice(u.SiteDenyCategories), encodeStringSlice(u.SiteDenyDomains), u.SiteFilterMode, encodeStringSlice(u.AllowIPs), u.ID)
	return err
}

func decodeStringSlice(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}
	var names []string
	if err := json.Unmarshal([]byte(raw), &names); err != nil {
		return []string{}
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n != "" {
			out = append(out, n)
		}
	}
	return out
}

func encodeStringSlice(names []string) string {
	if len(names) == 0 {
		return ""
	}
	raw, err := json.Marshal(names)
	if err != nil {
		return ""
	}
	return string(raw)
}

func SetUserTOTP(d *sql.DB, id int64, secret string, enabled bool) error {
	en := 0
	if enabled {
		en = 1
	}
	_, err := d.Exec(`UPDATE users SET totp_secret=?, totp_enabled=? WHERE id=?`, secret, en, id)
	return err
}

func ClearUserTOTP(d *sql.DB, id int64) error {
	return SetUserTOTP(d, id, "", false)
}

func SetUserPassword(d *sql.DB, id int64, hash string) error {
	_, err := d.Exec(`UPDATE users SET password_hash=? WHERE id=?`, hash, id)
	return err
}

func SetUserPasswordPlain(d *sql.DB, id int64, plain string) error {
	_, err := d.Exec(`UPDATE users SET password_plain=? WHERE id=?`, plain, id)
	return err
}

func ClearUserPasswordPlain(d *sql.DB, id int64) error {
	return SetUserPasswordPlain(d, id, "")
}

func DeleteSessionsForUserExcept(d *sql.DB, userID int64, keep string) error {
	if strings.TrimSpace(keep) == "" {
		return DeleteSessionsForUser(d, userID)
	}
	_, err := d.Exec(`DELETE FROM sessions WHERE user_id=? AND token!=?`, userID, keep)
	return err
}

func RotateSubToken(d *sql.DB, id int64) (string, error) {
	tok, err := RandomHex(16)
	if err != nil {
		return "", err
	}
	_, err = d.Exec(`UPDATE users SET sub_token=? WHERE id=?`, tok, id)
	return tok, err
}

func ResetUserTraffic(d *sql.DB, id int64) error {
	_, err := d.Exec(`UPDATE users SET used_up=0, used_down=0, cycle_start=? WHERE id=?`, now(), id)
	return err
}

// maxUserBilledBytes is 1 PiB. Package quotas are a few hundred G.
const maxUserBilledBytes int64 = 1 << 50

var ErrUsedNegative = errors.New("已用流量不能为负")
var ErrUsedTooBig = errors.New("已用流量过大")

// SetUserBilledTraffic replaces the quota counter. Both 单向 and 双向 then
// report this number. The billing cycle and daily history stay as they are.
// Later samples add on top of this baseline.
func SetUserBilledTraffic(d *sql.DB, id, billed int64) error {
	if billed < 0 {
		return ErrUsedNegative
	}
	if billed > maxUserBilledBytes {
		return ErrUsedTooBig
	}
	res, err := d.Exec(`UPDATE users SET used_up=0, used_down=? WHERE id=?`, billed, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func AddUserTraffic(d *sql.DB, id int64, up, down int64) error {
	_, err := d.Exec(`UPDATE users SET used_up=used_up+?, used_down=used_down+? WHERE id=?`, up, down, id)
	return err
}

type TrafficWrite struct {
	UserID     int64
	InboundID  int64
	BilledUp   int64
	BilledDown int64
	RawUp      int64
	RawDown    int64
}

func AddTrafficBatch(d *sql.DB, day string, items []TrafficWrite) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := writeTrafficTx(tx, d, day, items); err != nil {
		return err
	}
	return tx.Commit()
}

// AddTrafficBatchIdempotent bills items only if the stats frame
// (serverID, frameID) has not been recorded yet (T-01). The frame
// record and the traffic writes commit in one transaction, so a crash
// can never leave one without the other: a re-delivered frame whose
// original batch landed finds its record and is skipped (applied =
// false, no error — the caller acks it as success), while a frame
// whose batch never landed has no record and bills normally.
func AddTrafficBatchIdempotent(d *sql.DB, day string, items []TrafficWrite, serverID int64, frameID string) (bool, error) {
	if len(items) == 0 {
		return true, nil
	}
	tx, err := d.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO stats_frames(server_id, frame_id, created_at) VALUES(?,?,?)
		ON CONFLICT(server_id, frame_id) DO NOTHING`, serverID, frameID, ClockNow(d).Unix())
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return false, err
	} else if n == 0 {
		return false, nil // already billed: duplicate delivery
	}
	if err := writeTrafficTx(tx, d, day, items); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func writeTrafficTx(tx *sql.Tx, d *sql.DB, day string, items []TrafficWrite) error {
	now := ClockNow(d)
	hour := HourKey(now)
	cutoff := HourKey(now.Add(-48 * time.Hour))
	upStmt, err := tx.Prepare(`UPDATE users SET used_up=used_up+?, used_down=used_down+? WHERE id=?`)
	if err != nil {
		return err
	}
	defer upStmt.Close()
	dayStmt, err := tx.Prepare(`INSERT INTO traffic_daily(day,user_id,inbound_id,up,down) VALUES(?,?,?,?,?)
		ON CONFLICT(day,user_id,inbound_id) DO UPDATE SET up=up+excluded.up, down=down+excluded.down`)
	if err != nil {
		return err
	}
	defer dayStmt.Close()
	hourStmt, err := tx.Prepare(`INSERT INTO traffic_hourly(hour,up,down) VALUES(?,?,?)
		ON CONFLICT(hour) DO UPDATE SET up=up+excluded.up, down=down+excluded.down`)
	if err != nil {
		return err
	}
	defer hourStmt.Close()
	var hourUp, hourDown int64
	for _, it := range items {
		if it.BilledUp == 0 && it.BilledDown == 0 && it.RawUp == 0 && it.RawDown == 0 {
			continue
		}
		if _, err := upStmt.Exec(it.BilledUp, it.BilledDown, it.UserID); err != nil {
			return err
		}
		if _, err := dayStmt.Exec(day, it.UserID, it.InboundID, it.RawUp, it.RawDown); err != nil {
			return err
		}
		hourUp += it.RawUp
		hourDown += it.RawDown
	}
	if hourUp != 0 || hourDown != 0 {
		if _, err := hourStmt.Exec(hour, hourUp, hourDown); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM traffic_hourly WHERE hour<?`, cutoff); err != nil {
			return err
		}
	}
	return nil
}

func DeleteUser(d *sql.DB, id int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM tg_binds WHERE user_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM users WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func PutSession(d *sql.DB, token string, userID, expiresAt int64) error {
	_, err := d.Exec(`INSERT INTO sessions(token,user_id,expires_at) VALUES(?,?,?)`, token, userID, expiresAt)
	return err
}

func GetSessionUser(d *sql.DB, token string) (*User, error) {
	var uid, exp int64
	if err := d.QueryRow(`SELECT user_id, expires_at FROM sessions WHERE token=?`, token).Scan(&uid, &exp); err != nil {
		return nil, err
	}
	if exp < now() {
		_, _ = d.Exec(`DELETE FROM sessions WHERE token=?`, token)
		return nil, sql.ErrNoRows
	}
	return GetUser(d, uid)
}

func DeleteSession(d *sql.DB, token string) error {
	_, err := d.Exec(`DELETE FROM sessions WHERE token=?`, token)
	return err
}

func DeleteSessionsForUser(d *sql.DB, userID int64) error {
	_, err := d.Exec(`DELETE FROM sessions WHERE user_id=?`, userID)
	return err
}

type SessionCount struct {
	UserID   int64  `json:"user_id"`
	Username string `json:"username"`
	Count    int    `json:"count"`
}

func ListSessionCounts(d *sql.DB) ([]SessionCount, error) {
	rows, err := d.Query(`SELECT s.user_id, u.username, COUNT(*)
		FROM sessions s JOIN users u ON u.id=s.user_id
		WHERE s.expires_at>?
		GROUP BY s.user_id
		ORDER BY COUNT(*) DESC, s.user_id`, now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionCount
	for rows.Next() {
		var c SessionCount
		if err := rows.Scan(&c.UserID, &c.Username, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if out == nil {
		out = []SessionCount{}
	}
	return out, rows.Err()
}
