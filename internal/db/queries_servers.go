package db

import (
	"database/sql"
	"strings"
	"time"

	"liking/internal/geoip"
)

func CreateServer(d *sql.DB, name, publicHost, token string) (*Server, error) {
	res, err := d.Exec(`INSERT INTO servers(name,public_host,token,created_at) VALUES(?,?,?,?)`, name, publicHost, token, now())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return GetServer(d, id)
}

func GetServer(d *sql.DB, id int64) (*Server, error) {
	s := &Server{}
	var dis int
	err := d.QueryRow(`SELECT id,name,public_host,token,online,last_seen,agent_ver,os,arch,connect_ip,config_rev,last_error,last_error_at,cores,created_at,traffic_limit,port_min,port_max,expires_at,traffic_reset_day,disable_ipv6,region_auto,region_manual FROM servers WHERE id=?`, id).
		Scan(&s.ID, &s.Name, &s.PublicHost, &s.Token, &s.Online, &s.LastSeen, &s.AgentVer, &s.OS, &s.Arch, &s.ConnectIP, &s.ConfigRev, &s.LastError, &s.LastErrorAt, &s.Cores, &s.CreatedAt, &s.TrafficLimit, &s.PortMin, &s.PortMax, &s.ExpiresAt, &s.TrafficResetDay, &dis, &s.RegionAuto, &s.RegionManual)
	if err != nil {
		return nil, err
	}
	s.DisableIPv6 = dis == 1
	s.RegionEffective = s.regionEffective()
	return s, nil
}

// regionEffective is the display region: a manual override always wins
// over the auto-detected code.
func (s *Server) regionEffective() string {
	if s.RegionManual != "" {
		return s.RegionManual
	}
	return s.RegionAuto
}

func GetServerByToken(d *sql.DB, token string) (*Server, error) {
	var id int64
	if err := d.QueryRow(`SELECT id FROM servers WHERE token=?`, token).Scan(&id); err != nil {
		return nil, err
	}
	return GetServer(d, id)
}

func ListServers(d *sql.DB) ([]*Server, error) {
	ids, err := queryIDs(d, `SELECT id FROM servers ORDER BY id`)
	if err != nil {
		return nil, err
	}
	byID, err := ServersByIDs(d, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*Server, 0, len(ids))
	for _, id := range ids {
		if sv := byID[id]; sv != nil {
			out = append(out, sv)
		}
	}
	return out, nil
}

func UpdateServer(d *sql.DB, s *Server) error {
	dis := 0
	if s.DisableIPv6 {
		dis = 1
	}
	_, err := d.Exec(`UPDATE servers SET name=?, public_host=?, traffic_limit=?, port_min=?, port_max=?, expires_at=?, traffic_reset_day=?, disable_ipv6=?, region_manual=? WHERE id=?`, s.Name, s.PublicHost, s.TrafficLimit, s.PortMin, s.PortMax, s.ExpiresAt, s.TrafficResetDay, dis, s.RegionManual, s.ID)
	if err != nil {
		return err
	}
	s.RegionEffective = s.regionEffective()
	return nil
}

// serverRegionIP picks the address used for the offline GeoIP lookup: the
// agent's connect IP first (it is the instance's real egress address),
// then public_host when it is an IP literal. Hostnames are not resolved —
// the lookup must stay offline.
func serverRegionIP(s *Server) string {
	for _, cand := range []string{s.ConnectIP, s.PublicHost} {
		cand = strings.TrimSpace(cand)
		if cand != "" && geoip.Lookup(cand) != "" {
			return cand
		}
	}
	return ""
}

// RefreshServerRegionAuto recomputes region_auto from the server's current
// IP fields and caches it in the DB. region_manual is never modified.
// It updates s in place (RegionAuto / RegionEffective).
func RefreshServerRegionAuto(d *sql.DB, s *Server) error {
	if s == nil {
		return nil
	}
	cc := geoip.Lookup(serverRegionIP(s))
	if cc != s.RegionAuto {
		if _, err := d.Exec(`UPDATE servers SET region_auto=? WHERE id=?`, cc, s.ID); err != nil {
			return err
		}
		s.RegionAuto = cc
	}
	s.RegionEffective = s.regionEffective()
	return nil
}

func RotateServerToken(d *sql.DB, id int64) (string, error) {
	tok, err := RandomHex(20)
	if err != nil {
		return "", err
	}
	_, err = d.Exec(`UPDATE servers SET token=? WHERE id=?`, tok, id)
	return tok, err
}

func ServerOverQuota(s *Server, used int64) bool {
	return s != nil && s.TrafficLimit > 0 && used >= s.TrafficLimit
}

type TrafficSum struct {
	Up   int64
	Down int64
}

func ServerTrafficTotals(d *sql.DB) (map[int64]TrafficSum, error) {
	out, err := queryServerTraffic(d, `SELECT i.server_id, COALESCE(SUM(t.up),0), COALESCE(SUM(t.down),0)
		FROM inbounds i
		LEFT JOIN traffic_daily t ON t.inbound_id = i.id
		GROUP BY i.server_id`)
	if err != nil {
		return nil, err
	}
	// v0.11.0 #5: months folded into traffic_monthly are part of the
	// lifetime total; the daily window alone would under-report after
	// the first retention prune.
	monthly, err := queryServerTraffic(d, `SELECT i.server_id, COALESCE(SUM(t.up),0), COALESCE(SUM(t.down),0)
		FROM inbounds i
		JOIN traffic_monthly t ON t.inbound_id = i.id
		GROUP BY i.server_id`)
	if err != nil {
		return nil, err
	}
	for id, sum := range monthly {
		cur := out[id]
		cur.Up += sum.Up
		cur.Down += sum.Down
		out[id] = cur
	}
	return out, nil
}

func serverTrafficSince(d *sql.DB, fromDay string) (map[int64]TrafficSum, error) {
	return queryServerTraffic(d, `SELECT i.server_id, COALESCE(SUM(t.up),0), COALESCE(SUM(t.down),0)
		FROM inbounds i
		LEFT JOIN traffic_daily t ON t.inbound_id = i.id AND t.day >= ?
		GROUP BY i.server_id`, fromDay)
}

func queryServerTraffic(d *sql.DB, q string, args ...any) (map[int64]TrafficSum, error) {
	rows, err := d.Query(q, args...)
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

// ServerQuotaTotals is lifetime traffic, except servers with traffic_reset_day
// only count from the current monthly cycle.
// ServerUserCounts returns, per server id, the number of distinct
// non-admin users entitled to use that server.
//
// 人数定义 = 权益人数（与删除保护 protectedInbounds 同源，跨页可对账）：
// a user counts toward a server when ANY of these holds —
//   - their package includes an inbound on the server (package_inbounds);
//   - their package includes the server (package_servers) and the server
//     has platform inbounds (owner_user_id = 0) — entitlement flows
//     through inbounds, so a server with no platform inbound counts 0
//     via this leg;
//   - they own an inbound on the server (owner_user_id = user, e.g.
//     self-built transit landings).
//
// Binding alone counts: expired or over-quota users are NOT excluded.
// Packages in production are inbound-mode (the UI only submits
// inbound_ids), so the package_inbounds leg is the one that matters
// live; the package_servers leg is kept for parity with delete
// protection. One aggregate query for all servers — callers must not
// loop per server.
func ServerUserCounts(d *sql.DB) (map[int64]int64, error) {
	rows, err := d.Query(`SELECT server_id, COUNT(DISTINCT user_id) FROM (
		SELECT up.user_id AS user_id, i.server_id AS server_id
		FROM user_packages up
		JOIN users u ON u.id = up.user_id AND u.role != 'admin'
		JOIN package_inbounds pi ON pi.package_id = up.package_id
		JOIN inbounds i ON i.id = pi.inbound_id
		UNION
		SELECT up.user_id, i.server_id
		FROM user_packages up
		JOIN users u ON u.id = up.user_id AND u.role != 'admin'
		JOIN package_servers ps ON ps.package_id = up.package_id
		JOIN inbounds i ON i.server_id = ps.server_id AND i.owner_user_id = 0
		UNION
		SELECT u.id, i.server_id
		FROM users u
		JOIN inbounds i ON i.owner_user_id = u.id
		WHERE u.role != 'admin'
	) GROUP BY server_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var sid, n int64
		if err := rows.Scan(&sid, &n); err != nil {
			return nil, err
		}
		out[sid] = n
	}
	return out, rows.Err()
}

func ServerQuotaTotals(d *sql.DB, servers []*Server, now time.Time) (map[int64]TrafficSum, error) {
	lifetime, err := ServerTrafficTotals(d)
	if err != nil {
		return nil, err
	}
	if lifetime == nil {
		lifetime = map[int64]TrafficSum{}
	}
	if now.IsZero() {
		now = time.Now()
	}
	groups := map[string][]int64{}
	for _, s := range servers {
		day := ServerCycleStartDay(s, now)
		if day == "" {
			continue
		}
		groups[day] = append(groups[day], s.ID)
	}
	for day, ids := range groups {
		part, err := serverTrafficSince(d, day)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if t, ok := part[id]; ok {
				lifetime[id] = t
			} else {
				lifetime[id] = TrafficSum{}
			}
		}
	}
	return lifetime, nil
}

func DeleteServer(d *sql.DB, id int64) error {
	_, err := d.Exec(`DELETE FROM servers WHERE id=?`, id)
	return err
}

func MarkAllServersOffline(d *sql.DB) error {
	_, err := d.Exec(`UPDATE servers SET online=0`)
	return err
}

func MarkServerOnline(d *sql.DB, id int64, ver, osName, arch, ip string, cores []string) error {
	fill := shareFillIP(ip)
	_, err := d.Exec(`UPDATE servers SET online=1, last_seen=?, agent_ver=?, os=?, arch=?, connect_ip=?, cores=?,
		public_host=CASE WHEN TRIM(COALESCE(public_host,''))='' AND ?!='' THEN ? ELSE public_host END
		WHERE id=?`,
		now(), ver, osName, arch, ip, joinCores(cores), fill, fill, id)
	if err != nil {
		return err
	}
	// The connect IP may have changed since the last hello; re-run the
	// offline GeoIP lookup and cache the result in region_auto.
	if srv, err := GetServer(d, id); err == nil && srv != nil {
		_ = RefreshServerRegionAuto(d, srv)
	}
	return nil
}

func shareFillIP(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" || ip == "127.0.0.1" || ip == "::1" || ip == "localhost" {
		return ""
	}
	return ip
}

func SetServerCores(d *sql.DB, id int64, cores []string) error {
	_, err := d.Exec(`UPDATE servers SET cores=? WHERE id=?`, joinCores(cores), id)
	return err
}

func joinCores(cores []string) string {
	seen := map[string]struct{}{}
	var out []string
	for _, c := range cores {
		c = normalizeCoreName(c)
		if c == "" {
			continue
		}
		if _, ok := seen[c]; ok {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	return strings.Join(out, ",")
}

func normalizeCoreName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "sing-box", "singbox":
		return "singbox"
	default:
		return s
	}
}

func ServerHasCore(s *Server, core string) bool {
	if s == nil {
		return false
	}
	if strings.TrimSpace(s.Cores) == "" {
		return true
	}
	want := normalizeCoreName(core)
	if want == "" || want == "wireguard" {
		return true
	}
	for _, c := range strings.Split(s.Cores, ",") {
		if normalizeCoreName(c) == want {
			return true
		}
	}
	return false
}

func DisableInboundsOnPorts(d *sql.DB, serverID int64, ports []int) (int, error) {
	n := 0
	for _, p := range ports {
		if p < 1 || p > 65535 {
			continue
		}
		res, err := d.Exec(`UPDATE inbounds SET enabled=0 WHERE server_id=? AND port=? AND enabled=1`, serverID, p)
		if err != nil {
			return n, err
		}
		k, _ := res.RowsAffected()
		n += int(k)
	}
	return n, nil
}

func MarkServerOffline(d *sql.DB, id int64) error {
	_, err := d.Exec(`UPDATE servers SET online=0 WHERE id=?`, id)
	return err
}

func SetServerRev(d *sql.DB, id int64, rev string) error {
	_, err := d.Exec(`UPDATE servers SET config_rev=? WHERE id=?`, rev, id)
	return err
}

func SetServerApplyError(d *sql.DB, id int64, applyErr error) error {
	if applyErr == nil {
		_, err := d.Exec(`UPDATE servers SET last_error='', last_error_at=0 WHERE id=?`, id)
		return err
	}
	msg := applyErr.Error()
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	_, err := d.Exec(`UPDATE servers SET last_error=?, last_error_at=? WHERE id=?`, msg, now(), id)
	return err
}

func certAuto(v bool) int {
	if v {
		return 1
	}
	return 0
}

func scanCert(scan func(dest ...any) error, withPEM bool) (*Certificate, error) {
	c := &Certificate{}
	var auto int
	var err error
	if withPEM {
		err = scan(&c.ID, &c.Name, &c.CertPEM, &c.KeyPEM, &c.Domains, &c.Source, &c.ExpiresAt, &c.AcmeEmail, &c.LastError, &auto)
	} else {
		err = scan(&c.ID, &c.Name, &c.Domains, &c.Source, &c.ExpiresAt, &c.AcmeEmail, &c.LastError, &auto)
	}
	if err != nil {
		return nil, err
	}
	c.AutoRenew = auto != 0
	if c.Source == "" {
		c.Source = "upload"
	}
	return c, nil
}

func CreateCert(d *sql.DB, c *Certificate) (*Certificate, error) {
	if c.Source == "" {
		c.Source = "upload"
	}
	res, err := d.Exec(
		`INSERT INTO certificates(name,cert_pem,key_pem,domains,source,expires_at,acme_email,last_error,auto_renew) VALUES(?,?,?,?,?,?,?,?,?)`,
		c.Name, c.CertPEM, c.KeyPEM, c.Domains, c.Source, c.ExpiresAt, c.AcmeEmail, c.LastError, certAuto(c.AutoRenew),
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return GetCert(d, id)
}

func GetCert(d *sql.DB, id int64) (*Certificate, error) {
	return scanCert(d.QueryRow(`SELECT id,name,cert_pem,key_pem,domains,source,expires_at,acme_email,last_error,auto_renew FROM certificates WHERE id=?`, id).Scan, true)
}

func ListCerts(d *sql.DB) ([]*Certificate, error) {
	rows, err := d.Query(`SELECT id,name,domains,source,expires_at,acme_email,last_error,auto_renew FROM certificates ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Certificate
	for rows.Next() {
		c, err := scanCert(rows.Scan, false)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func ListCertIDsDueRenew(d *sql.DB, before int64) ([]int64, error) {
	rows, err := d.Query(`SELECT id FROM certificates WHERE source='acme-cf' AND auto_renew=1 AND expires_at>0 AND expires_at<=? ORDER BY id`, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func SetCertError(d *sql.DB, id int64, msg string) error {
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	_, err := d.Exec(`UPDATE certificates SET last_error=? WHERE id=?`, msg, id)
	return err
}

func DeleteCert(d *sql.DB, id int64) error {
	_, err := d.Exec(`DELETE FROM certificates WHERE id=?`, id)
	return err
}
