package db

import (
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"
)

type TrafficPoint struct {
	Day  string `json:"day,omitempty"`
	Hour string `json:"hour,omitempty"`
	Up   int64  `json:"up"`
	Down int64  `json:"down"`
}

type NamedTraffic struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Up   int64  `json:"up"`
	Down int64  `json:"down"`
}

func TrafficSeries(d *sql.DB, from, to string, userID, inboundID int64) ([]TrafficPoint, error) {
	q := `SELECT day, COALESCE(SUM(up),0), COALESCE(SUM(down),0) FROM traffic_daily WHERE day>=? AND day<=?`
	args := []any{from, to}
	if userID > 0 {
		q += ` AND user_id=?`
		args = append(args, userID)
	}
	if inboundID > 0 {
		q += ` AND inbound_id=?`
		args = append(args, inboundID)
	}
	q += ` GROUP BY day ORDER BY day`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrafficPoint
	for rows.Next() {
		var p TrafficPoint
		if err := rows.Scan(&p.Day, &p.Up, &p.Down); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if out == nil {
		out = []TrafficPoint{}
	}
	return out, rows.Err()
}

func TrafficHourSeries(d *sql.DB, from, to string) ([]TrafficPoint, error) {
	rows, err := d.Query(`SELECT hour, up, down FROM traffic_hourly WHERE hour>=? AND hour<=? ORDER BY hour`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrafficPoint
	for rows.Next() {
		var p TrafficPoint
		if err := rows.Scan(&p.Hour, &p.Up, &p.Down); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if out == nil {
		out = []TrafficPoint{}
	}
	return out, rows.Err()
}

func HourRange(now time.Time, n int) (from, to string) {
	if n < 1 {
		n = 24
	}
	end := hourFloor(now)
	start := end.Add(-time.Duration(n-1) * time.Hour)
	return HourKey(start), HourKey(end)
}

func FillTrafficHours(now time.Time, n int, got []TrafficPoint) []TrafficPoint {
	if n < 1 {
		n = 24
	}
	end := hourFloor(now)
	start := end.Add(-time.Duration(n-1) * time.Hour)
	idx := map[string]TrafficPoint{}
	for _, p := range got {
		idx[p.Hour] = p
	}
	var out []TrafficPoint
	for t := start; !t.After(end); t = t.Add(time.Hour) {
		key := HourKey(t)
		if p, ok := idx[key]; ok {
			out = append(out, p)
		} else {
			out = append(out, TrafficPoint{Hour: key})
		}
	}
	return out
}

func FillTrafficDays(from, to string, got []TrafficPoint) []TrafficPoint {
	start, err1 := time.ParseInLocation("2006-01-02", from, time.UTC)
	end, err2 := time.ParseInLocation("2006-01-02", to, time.UTC)
	if err1 != nil || err2 != nil || end.Before(start) {
		if got == nil {
			return []TrafficPoint{}
		}
		return got
	}
	idx := map[string]TrafficPoint{}
	for _, p := range got {
		idx[p.Day] = p
	}
	var out []TrafficPoint
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		if p, ok := idx[key]; ok {
			out = append(out, p)
		} else {
			out = append(out, TrafficPoint{Day: key})
		}
	}
	return out
}

func TrafficByUser(d *sql.DB, from, to string) ([]NamedTraffic, error) {
	rows, err := d.Query(`SELECT t.user_id, u.username, COALESCE(SUM(t.up),0), COALESCE(SUM(t.down),0)
		FROM traffic_daily t JOIN users u ON u.id=t.user_id
		WHERE t.day>=? AND t.day<=?
		GROUP BY t.user_id
		ORDER BY SUM(t.up)+SUM(t.down) DESC, t.user_id
		LIMIT 100`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNamedTraffic(rows)
}

func TrafficByInbound(d *sql.DB, from, to string, userID int64) ([]NamedTraffic, error) {
	q := `SELECT t.inbound_id, i.name, COALESCE(SUM(t.up),0), COALESCE(SUM(t.down),0)
		FROM traffic_daily t JOIN inbounds i ON i.id=t.inbound_id
		WHERE t.day>=? AND t.day<=?`
	args := []any{from, to}
	if userID > 0 {
		q += ` AND t.user_id=?`
		args = append(args, userID)
	}
	q += ` GROUP BY t.inbound_id ORDER BY SUM(t.up)+SUM(t.down) DESC, t.inbound_id LIMIT 100`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNamedTraffic(rows)
}

// TrafficDailyByServer returns per-day traffic points grouped by server
// (through its inbounds) for days in [from, to]. Days without traffic are
// absent; callers fill them with FillTrafficDays.
func TrafficDailyByServer(d *sql.DB, from, to string) (map[int64][]TrafficPoint, error) {
	rows, err := d.Query(`SELECT i.server_id, t.day, COALESCE(SUM(t.up),0), COALESCE(SUM(t.down),0)
		FROM traffic_daily t JOIN inbounds i ON i.id=t.inbound_id
		WHERE t.day>=? AND t.day<=?
		GROUP BY i.server_id, t.day ORDER BY t.day`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]TrafficPoint{}
	for rows.Next() {
		var id int64
		var p TrafficPoint
		if err := rows.Scan(&id, &p.Day, &p.Up, &p.Down); err != nil {
			return nil, err
		}
		out[id] = append(out[id], p)
	}
	return out, rows.Err()
}

// TrafficDailyByInbound is TrafficDailyByServer grouped by inbound.
func TrafficDailyByInbound(d *sql.DB, from, to string) (map[int64][]TrafficPoint, error) {
	rows, err := d.Query(`SELECT inbound_id, day, COALESCE(SUM(up),0), COALESCE(SUM(down),0)
		FROM traffic_daily
		WHERE day>=? AND day<=?
		GROUP BY inbound_id, day ORDER BY day`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]TrafficPoint{}
	for rows.Next() {
		var id int64
		var p TrafficPoint
		if err := rows.Scan(&id, &p.Day, &p.Up, &p.Down); err != nil {
			return nil, err
		}
		out[id] = append(out[id], p)
	}
	return out, rows.Err()
}

// TrafficDailyByUser is TrafficDailyByInbound grouped by user.
func TrafficDailyByUser(d *sql.DB, from, to string) (map[int64][]TrafficPoint, error) {
	rows, err := d.Query(`SELECT user_id, day, COALESCE(SUM(up),0), COALESCE(SUM(down),0)
		FROM traffic_daily
		WHERE day>=? AND day<=?
		GROUP BY user_id, day ORDER BY day`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]TrafficPoint{}
	for rows.Next() {
		var id int64
		var p TrafficPoint
		if err := rows.Scan(&id, &p.Day, &p.Up, &p.Down); err != nil {
			return nil, err
		}
		out[id] = append(out[id], p)
	}
	return out, rows.Err()
}

// UserLastActiveDays maps each user to the newest traffic_daily day
// (YYYY-MM-DD) on which they had any recorded traffic row. Users with no
// traffic rows are absent from the map.
func UserLastActiveDays(d *sql.DB) (map[int64]string, error) {
	rows, err := d.Query(`SELECT user_id, MAX(day) FROM (
		SELECT user_id, day FROM traffic_daily
		UNION ALL
		SELECT user_id, month || '-01' FROM traffic_monthly
	) GROUP BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var day sql.NullString
		if err := rows.Scan(&id, &day); err != nil {
			return nil, err
		}
		if day.Valid && day.String != "" {
			out[id] = day.String
		}
	}
	return out, rows.Err()
}

func scanNamedTraffic(rows *sql.Rows) ([]NamedTraffic, error) {
	var out []NamedTraffic
	for rows.Next() {
		var n NamedTraffic
		if err := rows.Scan(&n.ID, &n.Name, &n.Up, &n.Down); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	if out == nil {
		out = []NamedTraffic{}
	}
	return out, rows.Err()
}

func InboundTrafficTotals(d *sql.DB) (map[int64]TrafficSum, error) {
	rows, err := d.Query(`SELECT inbound_id, COALESCE(SUM(up),0), COALESCE(SUM(down),0) FROM (
		SELECT inbound_id, up, down FROM traffic_daily
		UNION ALL
		SELECT inbound_id, up, down FROM traffic_monthly
	) GROUP BY inbound_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]TrafficSum{}
	for rows.Next() {
		var id int64
		var s TrafficSum
		if err := rows.Scan(&id, &s.Up, &s.Down); err != nil {
			return nil, err
		}
		out[id] = s
	}
	return out, rows.Err()
}

func UserInboundTrafficTotals(d *sql.DB, userID int64) (map[int64]TrafficSum, error) {
	rows, err := d.Query(`SELECT inbound_id, COALESCE(SUM(up),0), COALESCE(SUM(down),0) FROM (
		SELECT inbound_id, up, down FROM traffic_daily WHERE user_id=?
		UNION ALL
		SELECT inbound_id, up, down FROM traffic_monthly WHERE user_id=?
	) GROUP BY inbound_id`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]TrafficSum{}
	for rows.Next() {
		var id int64
		var s TrafficSum
		if err := rows.Scan(&id, &s.Up, &s.Down); err != nil {
			return nil, err
		}
		out[id] = s
	}
	return out, rows.Err()
}

// UserBilledBytes is the quota-facing total.
// 单向 counts downlink only; 双向 counts uplink + downlink.
// Node multipliers are already folded into used_up / used_down at write time.
func UserBilledBytes(u *User, pkg *Package) int64 {
	if u == nil {
		return 0
	}
	if pkg != nil && pkg.Direction == "oneway" {
		return u.UsedDown
	}
	return u.UsedUp + u.UsedDown
}

func UserLimitBytes(u *User, pkg *Package) int64 {
	if u == nil {
		return 0
	}
	if u.TrafficLimit != nil {
		return *u.TrafficLimit
	}
	if pkg != nil {
		return pkg.TrafficBytes
	}
	return 0
}

func UserAccessOK(u *User, pkg *Package) bool {
	if u == nil || !u.Enabled || u.Role == "admin" {
		return u != nil && u.Enabled
	}
	if u.ExpiresAt > 0 && u.ExpiresAt < now() {
		return false
	}
	if u.PkgExpires > 0 && u.PkgExpires < now() {
		return false
	}
	// Missing package row (deleted or lookup failed) must not fail open.
	if pkg == nil {
		return false
	}
	lim := UserLimitBytes(u, pkg)
	if lim > 0 && UserBilledBytes(u, pkg) >= lim {
		return false
	}
	return true
}

func UserNeedsProvision(d *sql.DB, u *User) (bool, error) {
	if u == nil {
		return false, nil
	}
	var pkg *Package
	if u.PackageID != nil {
		p, err := GetPackage(d, *u.PackageID)
		if err == nil {
			pkg = p
		}
	}
	ok := UserAccessOK(u, pkg)
	clients, err := ListClientsByUser(d, u.ID)
	if err != nil {
		return true, err
	}
	for _, c := range clients {
		if c != nil && c.Enabled && !ok {
			return true, nil
		}
	}
	return false, nil
}

func InboundIDsForUser(d *sql.DB, u *User) ([]int64, error) {
	if u.Role == "admin" {
		// v0.12.0: the admin's own self-built forwards (owner = himself)
		// join his inbound set like any other user's, so his personal
		// chain forwards are provisioned and can enter his subscription
		// (through the personal list) instead of being invisible to him.
		return queryIDs(d, `SELECT id FROM inbounds WHERE owner_user_id=0 OR owner_user_id=? ORDER BY id`, u.ID)
	}
	var shared []int64
	if u.PackageID != nil {
		p, err := GetPackage(d, *u.PackageID)
		if err != nil {
			return nil, err
		}
		shared, err = PackageInboundIDs(d, p)
		if err != nil {
			return nil, err
		}
	}
	owned, err := queryIDs(d, `SELECT id FROM inbounds WHERE owner_user_id=? ORDER BY id`, u.ID)
	if err != nil {
		return nil, err
	}
	if len(owned) == 0 {
		return shared, nil
	}
	seen := map[int64]struct{}{}
	out := make([]int64, 0, len(shared)+len(owned))
	for _, id := range shared {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, id := range owned {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

func PackageInboundIDs(d *sql.DB, p *Package) ([]int64, error) {
	if p == nil {
		return nil, nil
	}
	if len(p.ServerIDs) > 0 {
		ph, args := intPlaceholders(p.ServerIDs)
		ids, err := queryIDs(d, `SELECT id FROM inbounds WHERE owner_user_id=0 AND server_id IN (`+ph+`) ORDER BY id`, args...)
		if err != nil {
			return nil, err
		}
		if ids == nil {
			ids = []int64{}
		}
		return ids, nil
	}
	if len(p.InboundIDs) == 0 {
		return []int64{}, nil
	}
	ph, args := intPlaceholders(p.InboundIDs)
	rows, err := queryIDs(d, `SELECT id FROM inbounds WHERE owner_user_id=0 AND id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	keep := map[int64]struct{}{}
	for _, id := range rows {
		keep[id] = struct{}{}
	}
	out := make([]int64, 0, len(rows))
	for _, id := range p.InboundIDs {
		if _, ok := keep[id]; ok {
			out = append(out, id)
		}
	}
	return out, nil
}

func intPlaceholders(ids []int64) (string, []any) {
	ph := make([]string, 0, len(ids))
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		ph = append(ph, "?")
		args = append(args, id)
	}
	return strings.Join(ph, ","), args
}

func AddAudit(d *sql.DB, userID *int64, action, detail string) {
	_, _ = d.Exec(`INSERT INTO audit(at,user_id,action,detail) VALUES(?,?,?,?)`, now(), userID, action, detail)
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func nz(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func EmailFor(userID, inboundID int64) string {
	return fmt.Sprintf("u%d.i%d", userID, inboundID)
}

func TouchServerLastSeen(d *sql.DB, id int64) error {
	_, err := d.Exec(`UPDATE servers SET last_seen=? WHERE id=?`, now(), id)
	return err
}

func UpdateCert(d *sql.DB, c *Certificate) error {
	_, err := d.Exec(`UPDATE certificates SET name=?, cert_pem=?, key_pem=?, domains=?, source=?, expires_at=?, acme_email=?, last_error=?, auto_renew=? WHERE id=?`,
		c.Name, c.CertPEM, c.KeyPEM, c.Domains, c.Source, c.ExpiresAt, c.AcmeEmail, c.LastError, certAuto(c.AutoRenew), c.ID)
	return err
}

func CountInboundsByCert(d *sql.DB, certID int64) (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM inbounds WHERE cert_id=?`, certID).Scan(&n)
	return n, err
}

func CountExitsTo(d *sql.DB, inboundID int64) (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM inbounds WHERE exit_inbound_id=?`, inboundID).Scan(&n)
	return n, err
}

// SetClientWGDialHost writes the per-user WireGuard endpoint override for
// one (inbound, user) client row. Both the admin and the user write through
// here so there is exactly one field and one validation outcome. An empty
// value clears the override and restores the default endpoint.
func SetClientWGDialHost(d *sql.DB, inboundID, userID int64, host string) error {
	_, err := d.Exec(`UPDATE clients SET wg_dial_host=? WHERE inbound_id=? AND user_id=?`, host, inboundID, userID)
	return err
}

func GetClient(d *sql.DB, inboundID, userID int64) (*Client, error) {
	c := &Client{}
	var en int
	err := d.QueryRow(`SELECT id,inbound_id,user_id,email,uuid,password,username,enabled,wg_dial_host FROM clients WHERE inbound_id=? AND user_id=?`, inboundID, userID).
		Scan(&c.ID, &c.InboundID, &c.UserID, &c.Email, &c.UUID, &c.Password, &c.Username, &en, &c.WGDialHost)
	if err != nil {
		return nil, err
	}
	c.Enabled = en == 1
	return c, nil
}

func DeleteClientsNotIn(d *sql.DB, userID int64, keep []int64) error {
	if len(keep) == 0 {
		return DeleteClientsForUser(d, userID)
	}
	args := make([]any, 0, 1+len(keep))
	args = append(args, userID)
	var b strings.Builder
	b.WriteString(`DELETE FROM clients WHERE user_id=? AND inbound_id NOT IN (`)
	for i, id := range keep {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('?')
		args = append(args, id)
	}
	b.WriteByte(')')
	_, err := d.Exec(b.String(), args...)
	return err
}

func ListAudit(d *sql.DB, limit int) ([]*Audit, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.Query(`SELECT id,at,user_id,action,detail FROM audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Audit
	for rows.Next() {
		a := &Audit{}
		var uid sql.NullInt64
		if err := rows.Scan(&a.ID, &a.At, &uid, &a.Action, &a.Detail); err != nil {
			return nil, err
		}
		if uid.Valid {
			v := uid.Int64
			a.UserID = &v
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func normalizeMultiplier(m float64) (float64, error) {
	if math.IsNaN(m) || math.IsInf(m, 0) {
		return 0, fmt.Errorf("倍率无效")
	}
	if m <= 0 {
		return 1, nil
	}
	if m > 1000 {
		return 0, fmt.Errorf("倍率不能超过 1000")
	}
	return m, nil
}

func PackageMultiplier(p *Package, inboundID int64) float64 {
	if p == nil {
		return 1
	}
	for i, id := range p.InboundIDs {
		if id == inboundID {
			if i < len(p.Multipliers) && p.Multipliers[i] > 0 {
				return p.Multipliers[i]
			}
			return 1
		}
	}
	return 1
}

// TransitEntryOK reports a shared direct node that can authorize its machine
// as a personal forward entry. Chain lines, port forwards, and WireGuard cannot.
func TransitEntryOK(in *Inbound) bool {
	if in == nil || in.OwnerUserID != 0 {
		return false
	}
	if in.LineKind == "chain" || strings.TrimSpace(in.ExitURI) != "" {
		return false
	}
	switch in.Profile {
	case "", "port-forward", "wireguard":
		return false
	default:
		return true
	}
}

func UserIDsByPackage(d *sql.DB, packageID int64) ([]int64, error) {
	return queryIDs(d, `SELECT user_id FROM user_packages WHERE package_id=? ORDER BY user_id`, packageID)
}

func PackageIDsByInbound(d *sql.DB, inboundID int64) ([]int64, error) {
	return queryIDs(d, `SELECT package_id FROM package_inbounds WHERE inbound_id=? ORDER BY package_id`, inboundID)
}

func CountOwnedInbounds(d *sql.DB, userID int64) (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM inbounds WHERE owner_user_id=?`, userID).Scan(&n)
	return n, err
}

func ListInboundsByOwner(d *sql.DB, userID int64) ([]*Inbound, error) {
	ids, err := queryIDs(d, `SELECT id FROM inbounds WHERE owner_user_id=? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	return getInbounds(d, ids)
}

func SetInboundRunState(d *sql.DB, id int64, enabled, authHold bool) error {
	_, err := d.Exec(`UPDATE inbounds SET enabled=?, auth_hold=? WHERE id=?`, boolInt(enabled), boolInt(authHold), id)
	return err
}

func DeleteOwnedInbounds(d *sql.DB, userID int64) ([]int64, error) {
	servers, err := queryIDs(d, `SELECT DISTINCT server_id FROM inbounds WHERE owner_user_id=?`, userID)
	if err != nil {
		return nil, err
	}
	if _, err := d.Exec(`DELETE FROM inbounds WHERE owner_user_id=?`, userID); err != nil {
		return nil, err
	}
	return servers, nil
}

// ValidatePackageNodes rejects personal forwards inside a shared package, and
// transit marks that are not a checked direct node.
func ValidatePackageNodes(d *sql.DB, inboundIDs, transitIDs []int64) error {
	picked := map[int64]struct{}{}
	for _, id := range inboundIDs {
		if id <= 0 {
			continue
		}
		if _, ok := picked[id]; ok {
			continue
		}
		picked[id] = struct{}{}
		in, err := GetInbound(d, id)
		if err != nil {
			return fmt.Errorf("节点不存在")
		}
		if in.OwnerUserID != 0 {
			return fmt.Errorf("这是用户自己的中转，不能放进套餐")
		}
	}
	for _, id := range transitIDs {
		if id <= 0 {
			continue
		}
		if _, ok := picked[id]; !ok {
			return fmt.Errorf("中转入口必须是已勾选的节点")
		}
		in, err := GetInbound(d, id)
		if err != nil {
			return fmt.Errorf("节点不存在")
		}
		if !TransitEntryOK(in) {
			return fmt.Errorf("链式线路、端口中转和 WireGuard 不能当中转入口")
		}
	}
	return nil
}

func transitServerSet(d *sql.DB, u *User) (map[int64]struct{}, error) {
	out := map[int64]struct{}{}
	if u == nil {
		return out, nil
	}
	// v0.12.0: the admin has no package; his personal-transit entries are
	// every platform node that may act as an entry (TransitEntryOK), so
	// every server hosting one is an authorized transit server for him.
	if u.Role == "admin" {
		entries, err := adminTransitEntries(d)
		if err != nil {
			return out, err
		}
		for _, in := range entries {
			out[in.ServerID] = struct{}{}
		}
		return out, nil
	}
	if u.PackageID == nil {
		return out, nil
	}
	p, err := GetPackage(d, *u.PackageID)
	if err != nil {
		return out, nil
	}
	for _, id := range p.TransitIDs {
		in, err := GetInbound(d, id)
		if err != nil || in == nil || !TransitEntryOK(in) {
			continue
		}
		out[in.ServerID] = struct{}{}
	}
	return out, nil
}

// UserHasTransit reports that the user's package marks at least one entry.
func UserHasTransit(d *sql.DB, u *User) bool {
	set, err := transitServerSet(d, u)
	return err == nil && len(set) > 0
}

// UserTransitServer reports that this machine is still marked on the user's package.
func UserTransitServer(d *sql.DB, u *User, serverID int64) bool {
	if serverID == 0 {
		return false
	}
	set, err := transitServerSet(d, u)
	if err != nil {
		return false
	}
	_, ok := set[serverID]
	return ok
}

// adminTransitEntries lists every platform inbound that may act as a
// personal-transit entry for the admin (v0.12.0: the admin has no
// package transit marks, so all eligible platform nodes are his pool).
func adminTransitEntries(d *sql.DB) ([]*Inbound, error) {
	ids, err := queryIDs(d, `SELECT id FROM inbounds WHERE owner_user_id=0 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	all, err := getInbounds(d, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*Inbound, 0, len(all))
	for _, in := range all {
		if TransitEntryOK(in) {
			out = append(out, in)
		}
	}
	return out, nil
}

// TransitEntries are the marked nodes this user may clone as a personal entry.
func TransitEntries(d *sql.DB, u *User) ([]*Inbound, error) {
	if u != nil && u.Role == "admin" {
		return adminTransitEntries(d)
	}
	if u == nil || u.PackageID == nil {
		return []*Inbound{}, nil
	}
	p, err := GetPackage(d, *u.PackageID)
	if err != nil {
		return []*Inbound{}, nil
	}
	out := make([]*Inbound, 0, len(p.TransitIDs))
	seen := map[int64]struct{}{}
	for _, id := range p.TransitIDs {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		in, err := GetInbound(d, id)
		if err != nil || in == nil || !TransitEntryOK(in) {
			continue
		}
		out = append(out, in)
	}
	return out, nil
}

// SyncUserForwards stops personal forwards whose machine is no longer marked,
// and resumes ones that were stopped only because the mark was removed.
func SyncUserForwards(d *sql.DB, u *User) error {
	if u == nil || u.ID == 0 {
		return nil
	}
	allowed, err := transitServerSet(d, u)
	if err != nil {
		return err
	}
	owned, err := ListInboundsByOwner(d, u.ID)
	if err != nil {
		return err
	}
	for _, in := range owned {
		if in == nil {
			continue
		}
		_, ok := allowed[in.ServerID]
		if ok {
			if in.AuthHold {
				if err := SetInboundRunState(d, in.ID, true, false); err != nil {
					return err
				}
			}
			continue
		}
		if in.Enabled {
			if err := SetInboundRunState(d, in.ID, false, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func DeleteExpiredSessions(d *sql.DB) error {
	_, err := d.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now())
	return err
}

// UserAccessCertainlyOK reports whether u is definitely access-ok
// using only fields already on the struct (as loaded by GetUser /
// UsersByIDs, whose attach step derives TrafficCap and BilledBytes
// from the same package figures UserAccessOK consults). It is a
// strict subset of UserAccessOK: it returns false whenever any input
// UserAccessOK would need is missing — notably when the user has no
// package binding, because UserAccessOK fails closed on a missing
// package row. Callers use it only to skip work, never to grant.
func UserAccessCertainlyOK(u *User) bool {
	if u == nil || !u.Enabled {
		return false
	}
	if u.Role == "admin" {
		return true
	}
	if u.PackageID == nil {
		return false
	}
	if u.ExpiresAt > 0 && u.ExpiresAt < now() {
		return false
	}
	if u.PkgExpires > 0 && u.PkgExpires < now() {
		return false
	}
	if u.TrafficCap > 0 && u.BilledBytes >= u.TrafficCap {
		return false
	}
	return true
}

// InboundIDsForUserWithPackage is InboundIDsForUser with the user's
// package already loaded (v0.11.0 #11: enforce rounds resolve each
// package once and share it). pkg is used only when it matches
// u.PackageID; a nil pkg falls back to loading it, preserving the
// original error behaviour.
func InboundIDsForUserWithPackage(d *sql.DB, u *User, pkg *Package) ([]int64, error) {
	if u.PackageID == nil || (pkg != nil && pkg.ID == *u.PackageID) {
		if u.Role == "admin" {
			return queryIDs(d, `SELECT id FROM inbounds WHERE owner_user_id=0 OR owner_user_id=? ORDER BY id`, u.ID)
		}
		var shared []int64
		var err error
		if u.PackageID != nil {
			shared, err = PackageInboundIDs(d, pkg)
			if err != nil {
				return nil, err
			}
		}
		owned, err := queryIDs(d, `SELECT id FROM inbounds WHERE owner_user_id=? ORDER BY id`, u.ID)
		if err != nil {
			return nil, err
		}
		if len(owned) == 0 {
			return shared, nil
		}
		seen := map[int64]struct{}{}
		out := make([]int64, 0, len(shared)+len(owned))
		for _, id := range shared {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
		for _, id := range owned {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
		return out, nil
	}
	return InboundIDsForUser(d, u)
}
