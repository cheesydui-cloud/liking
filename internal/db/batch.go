package db

import (
	"database/sql"
	"strings"
)

// Batch loaders (v0.11.0 #6/#17). The list and billing hot paths used
// to resolve every row with a per-id Get (ListUsers: 2 queries per
// user; applySamples: 4–5 queries per sample). These loaders return
// exactly the same structs as their per-id counterparts — same column
// sets, same post-processing — in a constant number of queries.

func idPlaceholders(ids []int64) (string, []any) {
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	return strings.Join(ph, ","), args
}

// ClientsByIdentities resolves a set of identity strings (emails or
// usernames) in one query. The returned map is keyed by the identity
// string; email matches win over username matches, mirroring
// ClientByIdentity's email-first order, and the lowest client id wins
// within each kind, mirroring its ORDER BY id lookups.
func ClientsByIdentities(d *sql.DB, identities []string) (map[string]*Client, error) {
	out := map[string]*Client{}
	if len(identities) == 0 {
		return out, nil
	}
	seen := map[string]struct{}{}
	var uniq []string
	for _, id := range identities {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return out, nil
	}
	ph := make([]string, len(uniq))
	args := make([]any, len(uniq))
	for i, id := range uniq {
		ph[i] = "?"
		args[i] = id
	}
	in := strings.Join(ph, ",")
	both := append(append([]any{}, args...), args...)
	rows, err := d.Query(`SELECT id,inbound_id,user_id,email,uuid,password,username,enabled,wg_dial_host FROM clients
		WHERE email IN (`+in+`) OR username IN (`+in+`) ORDER BY id`, both...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var clients []*Client
	for rows.Next() {
		c := &Client{}
		var en int
		if err := rows.Scan(&c.ID, &c.InboundID, &c.UserID, &c.Email, &c.UUID, &c.Password, &c.Username, &en, &c.WGDialHost); err != nil {
			return nil, err
		}
		c.Enabled = en == 1
		clients = append(clients, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Email keys first (ClientByIdentity tries email before username),
	// then username keys for identities no email claimed.
	for _, c := range clients {
		if _, want := seen[c.Email]; want {
			if _, ok := out[c.Email]; !ok {
				out[c.Email] = c
			}
		}
	}
	for _, c := range clients {
		if c.Username == "" {
			continue
		}
		if _, want := seen[c.Username]; want {
			if _, ok := out[c.Username]; !ok {
				out[c.Username] = c
			}
		}
	}
	return out, nil
}

// InboundsByIDs mirrors GetInbound for a set of ids in one query.
func InboundsByIDs(d *sql.DB, ids []int64) (map[int64]*Inbound, error) {
	out := map[int64]*Inbound{}
	if len(ids) == 0 {
		return out, nil
	}
	ph, args := idPlaceholders(ids)
	rows, err := d.Query(`SELECT i.id,i.server_id,i.name,i.profile,i.protocol,i.network,i.security,i.core,i.listen,i.port,i.enabled,i.settings,i.cert_id,i.line_kind,i.exit_inbound_id,i.exit_uri,i.reject_cn,i.owner_user_id,i.entry_inbound_id,i.auth_hold,i.created_at,
		s.name, s.public_host, s.connect_ip, s.online
		FROM inbounds i JOIN servers s ON s.id=i.server_id WHERE i.id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		in := &Inbound{}
		var en, rejectCN, authHold int
		var certID, exitID sql.NullInt64
		if err := rows.Scan(&in.ID, &in.ServerID, &in.Name, &in.Profile, &in.Protocol, &in.Network, &in.Security, &in.Core, &in.Listen, &in.Port, &en, &in.Settings, &certID, &in.LineKind, &exitID, &in.ExitURI, &rejectCN, &in.OwnerUserID, &in.EntryInboundID, &authHold, &in.CreatedAt,
			&in.ServerName, &in.ServerHost, &in.ConnectIP, &in.ServerOnline); err != nil {
			return nil, err
		}
		in.Enabled = en == 1
		in.RejectCN = rejectCN == 1
		in.AuthHold = authHold == 1
		if certID.Valid {
			v := certID.Int64
			in.CertID = &v
		}
		if exitID.Valid {
			v := exitID.Int64
			in.ExitInboundID = &v
		}
		out[in.ID] = in
	}
	return out, rows.Err()
}

// UsersByIDs mirrors GetUser (including package attach and billing
// derivation) for a set of ids in two queries.
func UsersByIDs(d *sql.DB, ids []int64) (map[int64]*User, error) {
	out := map[int64]*User{}
	if len(ids) == 0 {
		return out, nil
	}
	ph, args := idPlaceholders(ids)
	rows, err := d.Query(`SELECT id,username,password_hash,role,remark,enabled,expires_at,traffic_limit,used_up,used_down,cycle_start,sub_token,created_at,totp_secret,totp_enabled,traffic_reset_day,password_plain,speed_limit,sub_rule_preset,sub_rule_categories,site_deny_categories,site_deny_domains,site_filter_mode,allow_ips FROM users WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		u := &User{}
		var en int
		var tlim sql.NullInt64
		var totpEn int
		var catsRaw, denyCatsRaw, denyDomsRaw, allowRaw string
		if err := rows.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.Remark, &en, &u.ExpiresAt, &tlim, &u.UsedUp, &u.UsedDown, &u.CycleStart, &u.SubToken, &u.CreatedAt, &u.TOTPSecret, &totpEn, &u.TrafficResetDay, &u.PasswordPlain, &u.SpeedLimit, &u.SubRulePreset, &catsRaw, &denyCatsRaw, &denyDomsRaw, &u.SiteFilterMode, &allowRaw); err != nil {
			rows.Close()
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
		out[u.ID] = u
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	// Batch version of attachPackage: one join for every user at once.
	prows, err := d.Query(`SELECT up.user_id, p.id, p.name, p.traffic_bytes, p.direction, up.expires_at
		FROM user_packages up JOIN packages p ON p.id=up.package_id WHERE up.user_id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer prows.Close()
	pkgs := map[int64]*Package{}
	for prows.Next() {
		var uid, pid, exp, trafficBytes int64
		var name, direction string
		if err := prows.Scan(&uid, &pid, &name, &trafficBytes, &direction, &exp); err != nil {
			return nil, err
		}
		if u := out[uid]; u != nil {
			u.PackageID = &pid
			u.PackageName = name
			u.PkgExpires = exp
			pkgs[uid] = &Package{ID: pid, Name: name, TrafficBytes: trafficBytes, Direction: direction}
		}
	}
	if err := prows.Err(); err != nil {
		return nil, err
	}
	for id, u := range out {
		applyUserBilling(u, pkgs[id])
	}
	return out, nil
}

// ServersByIDs mirrors GetServer for a set of ids in one query.
func ServersByIDs(d *sql.DB, ids []int64) (map[int64]*Server, error) {
	out := map[int64]*Server{}
	if len(ids) == 0 {
		return out, nil
	}
	ph, args := idPlaceholders(ids)
	rows, err := d.Query(`SELECT id,name,public_host,token,online,last_seen,agent_ver,os,arch,connect_ip,config_rev,last_error,last_error_at,cores,created_at,traffic_limit,port_min,port_max,expires_at,traffic_reset_day,disable_ipv6,region_auto,region_manual FROM servers WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		s := &Server{}
		var dis int
		if err := rows.Scan(&s.ID, &s.Name, &s.PublicHost, &s.Token, &s.Online, &s.LastSeen, &s.AgentVer, &s.OS, &s.Arch, &s.ConnectIP, &s.ConfigRev, &s.LastError, &s.LastErrorAt, &s.Cores, &s.CreatedAt, &s.TrafficLimit, &s.PortMin, &s.PortMax, &s.ExpiresAt, &s.TrafficResetDay, &dis, &s.RegionAuto, &s.RegionManual); err != nil {
			return nil, err
		}
		s.DisableIPv6 = dis == 1
		s.RegionEffective = s.regionEffective()
		out[s.ID] = s
	}
	return out, rows.Err()
}

// PackagesByIDs mirrors GetPackage for a set of ids in three queries
// (rows, inbound bindings, server bindings) regardless of set size.
func PackagesByIDs(d *sql.DB, ids []int64) (map[int64]*Package, error) {
	out := map[int64]*Package{}
	if len(ids) == 0 {
		return out, nil
	}
	ph, args := idPlaceholders(ids)
	rows, err := d.Query(`SELECT id,name,traffic_bytes,cycle_days,reset_day,direction,created_at,speed_limit,sub_rule_preset,sub_rule_categories,site_deny_categories,site_deny_domains,site_filter_mode,reset_mode,leak_protect,remark,price_cents,user_guide FROM packages WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		p := &Package{}
		var catsRaw, denyCatsRaw, denyDomsRaw string
		var leak int
		if err := rows.Scan(&p.ID, &p.Name, &p.TrafficBytes, &p.CycleDays, &p.ResetDay, &p.Direction, &p.CreatedAt, &p.SpeedLimit, &p.SubRulePreset, &catsRaw, &denyCatsRaw, &denyDomsRaw, &p.SiteFilterMode, &p.ResetMode, &leak, &p.Remark, &p.PriceCents, &p.UserGuide); err != nil {
			rows.Close()
			return nil, err
		}
		p.ServerIDs = []int64{}
		p.ForwardIDs = []int64{}
		p.LeakProtect = leak != 0
		p.SubRuleCategories = decodeStringSlice(catsRaw)
		p.SiteDenyCategories = decodeStringSlice(denyCatsRaw)
		p.SiteDenyDomains = decodeStringSlice(denyDomsRaw)
		out[p.ID] = p
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	irows, err := d.Query(`SELECT package_id, inbound_id, multiplier, transit FROM package_inbounds WHERE package_id IN (`+ph+`) ORDER BY inbound_id`, args...)
	if err != nil {
		return nil, err
	}
	for irows.Next() {
		var pid, iid int64
		var m float64
		var transit int
		if err := irows.Scan(&pid, &iid, &m, &transit); err != nil {
			irows.Close()
			return nil, err
		}
		if p := out[pid]; p != nil {
			p.InboundIDs = append(p.InboundIDs, iid)
			p.Multipliers = append(p.Multipliers, m)
			if transit != 0 {
				p.TransitIDs = append(p.TransitIDs, iid)
			}
		}
	}
	if err := irows.Err(); err != nil {
		irows.Close()
		return nil, err
	}
	irows.Close()
	srows, err := d.Query(`SELECT package_id, server_id FROM package_servers WHERE package_id IN (`+ph+`) ORDER BY server_id`, args...)
	if err != nil {
		return nil, err
	}
	defer srows.Close()
	for srows.Next() {
		var pid, sid int64
		if err := srows.Scan(&pid, &sid); err != nil {
			return nil, err
		}
		if p := out[pid]; p != nil {
			p.ServerIDs = append(p.ServerIDs, sid)
		}
	}
	if err := srows.Err(); err != nil {
		return nil, err
	}
	srows.Close()
	frows, err := d.Query(`SELECT package_id, forward_id FROM package_forwards WHERE package_id IN (`+ph+`) ORDER BY forward_id`, args...)
	if err != nil {
		return nil, err
	}
	defer frows.Close()
	for frows.Next() {
		var pid, fid int64
		if err := frows.Scan(&pid, &fid); err != nil {
			return nil, err
		}
		if p := out[pid]; p != nil {
			p.ForwardIDs = append(p.ForwardIDs, fid)
		}
	}
	return out, frows.Err()
}
