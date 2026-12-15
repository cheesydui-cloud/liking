package db

import (
	"database/sql"
	"fmt"
	"strings"
)

func CreateInbound(d *sql.DB, in *Inbound) (*Inbound, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if in.Port != 0 {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM inbounds WHERE server_id=? AND port=?`, in.ServerID, in.Port).Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, fmt.Errorf("该服务器上端口已被占用")
		}
	}
	res, err := tx.Exec(`INSERT INTO inbounds(server_id,name,profile,protocol,network,security,core,listen,port,enabled,settings,cert_id,line_kind,exit_inbound_id,exit_uri,reject_cn,owner_user_id,entry_inbound_id,auth_hold,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		in.ServerID, in.Name, in.Profile, in.Protocol, in.Network, in.Security, in.Core, in.Listen, in.Port, boolInt(in.Enabled),
		in.Settings, in.CertID, nz(in.LineKind, "direct"), in.ExitInboundID, in.ExitURI, boolInt(in.RejectCN), in.OwnerUserID, in.EntryInboundID, boolInt(in.AuthHold), now())
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return GetInbound(d, id)
}

func GetInbound(d *sql.DB, id int64) (*Inbound, error) {
	in := &Inbound{}
	var en, rejectCN, authHold int
	var certID, exitID sql.NullInt64
	err := d.QueryRow(`SELECT i.id,i.server_id,i.name,i.profile,i.protocol,i.network,i.security,i.core,i.listen,i.port,i.enabled,i.settings,i.cert_id,i.line_kind,i.exit_inbound_id,i.exit_uri,i.reject_cn,i.owner_user_id,i.entry_inbound_id,i.auth_hold,i.created_at,
		s.name, s.public_host, s.connect_ip, s.online
		FROM inbounds i JOIN servers s ON s.id=i.server_id WHERE i.id=?`, id).
		Scan(&in.ID, &in.ServerID, &in.Name, &in.Profile, &in.Protocol, &in.Network, &in.Security, &in.Core, &in.Listen, &in.Port, &en, &in.Settings, &certID, &in.LineKind, &exitID, &in.ExitURI, &rejectCN, &in.OwnerUserID, &in.EntryInboundID, &authHold, &in.CreatedAt,
			&in.ServerName, &in.ServerHost, &in.ConnectIP, &in.ServerOnline)
	if err != nil {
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
	return in, nil
}

func ListInbounds(d *sql.DB) ([]*Inbound, error) {
	ids, err := queryIDs(d, `SELECT id FROM inbounds ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return getInbounds(d, ids)
}

func ListInboundsByServer(d *sql.DB, serverID int64) ([]*Inbound, error) {
	ids, err := queryIDs(d, `SELECT id FROM inbounds WHERE server_id=? ORDER BY id`, serverID)
	if err != nil {
		return nil, err
	}
	return getInbounds(d, ids)
}

func getInbounds(d *sql.DB, ids []int64) ([]*Inbound, error) {
	byID, err := InboundsByIDs(d, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*Inbound, 0, len(ids))
	for _, id := range ids {
		if in := byID[id]; in != nil {
			out = append(out, in)
		}
	}
	return out, nil
}

func UsedPortsOnServer(d *sql.DB, serverID int64, excludeID int64) (map[int]struct{}, error) {
	rows, err := d.Query(`SELECT id, port FROM inbounds WHERE server_id=?`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	used := map[int]struct{}{}
	for rows.Next() {
		var id int64
		var port int
		if err := rows.Scan(&id, &port); err != nil {
			return nil, err
		}
		if id == excludeID {
			continue
		}
		used[port] = struct{}{}
	}
	return used, rows.Err()
}

func UpdateInbound(d *sql.DB, in *Inbound) error {
	_, err := d.Exec(`UPDATE inbounds SET name=?, port=?, enabled=?, settings=?, cert_id=?, line_kind=?, exit_inbound_id=?, exit_uri=?, reject_cn=? WHERE id=?`,
		in.Name, in.Port, boolInt(in.Enabled), in.Settings, in.CertID, nz(in.LineKind, "direct"), in.ExitInboundID, in.ExitURI, boolInt(in.RejectCN), in.ID)
	return err
}

func DeleteInbound(d *sql.DB, id int64) error {
	_, err := d.Exec(`DELETE FROM inbounds WHERE id=?`, id)
	return err
}

func UpsertClient(d *sql.DB, c *Client) error {
	_, err := d.Exec(`INSERT INTO clients(inbound_id,user_id,email,uuid,password,username,enabled) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(inbound_id,user_id) DO UPDATE SET email=excluded.email, uuid=excluded.uuid, password=excluded.password, username=excluded.username, enabled=excluded.enabled`,
		c.InboundID, c.UserID, c.Email, c.UUID, c.Password, c.Username, boolInt(c.Enabled))
	return err
}

func ListClientsByInbound(d *sql.DB, inboundID int64) ([]*Client, error) {
	rows, err := d.Query(`SELECT id,inbound_id,user_id,email,uuid,password,username,enabled,wg_dial_host FROM clients WHERE inbound_id=? ORDER BY id`, inboundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanClients(rows)
}

func ListClientsByUser(d *sql.DB, userID int64) ([]*Client, error) {
	rows, err := d.Query(`SELECT id,inbound_id,user_id,email,uuid,password,username,enabled,wg_dial_host FROM clients WHERE user_id=? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanClients(rows)
}

func scanClients(rows *sql.Rows) ([]*Client, error) {
	var out []*Client
	for rows.Next() {
		c := &Client{}
		var en int
		if err := rows.Scan(&c.ID, &c.InboundID, &c.UserID, &c.Email, &c.UUID, &c.Password, &c.Username, &en, &c.WGDialHost); err != nil {
			return nil, err
		}
		c.Enabled = en == 1
		out = append(out, c)
	}
	return out, rows.Err()
}

func DeleteClientsForUser(d *sql.DB, userID int64) error {
	_, err := d.Exec(`DELETE FROM clients WHERE user_id=?`, userID)
	return err
}

func AddDailyTraffic(d *sql.DB, day string, userID, inboundID, up, down int64) error {
	_, err := d.Exec(`INSERT INTO traffic_daily(day,user_id,inbound_id,up,down) VALUES(?,?,?,?,?)
		ON CONFLICT(day,user_id,inbound_id) DO UPDATE SET up=up+excluded.up, down=down+excluded.down`,
		day, userID, inboundID, up, down)
	return err
}

func ClientByEmail(d *sql.DB, email string) (*Client, error) {
	c := &Client{}
	var en int
	err := d.QueryRow(`SELECT id,inbound_id,user_id,email,uuid,password,username,enabled,wg_dial_host FROM clients WHERE email=?`, email).
		Scan(&c.ID, &c.InboundID, &c.UserID, &c.Email, &c.UUID, &c.Password, &c.Username, &en, &c.WGDialHost)
	if err != nil {
		return nil, err
	}
	c.Enabled = en == 1
	return c, nil
}

func ClientsByUsernames(d *sql.DB, names []string) ([]*Client, error) {
	ph, args := strPlaceholders(names)
	if ph == "" {
		return nil, nil
	}
	rows, err := d.Query(`SELECT id,inbound_id,user_id,email,uuid,password,username,enabled,wg_dial_host FROM clients WHERE username IN (`+ph+`) ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanClients(rows)
}

func ClientsByUUIDs(d *sql.DB, ids []string) ([]*Client, error) {
	ph, args := strPlaceholders(ids)
	if ph == "" {
		return nil, nil
	}
	rows, err := d.Query(`SELECT id,inbound_id,user_id,email,uuid,password,username,enabled,wg_dial_host FROM clients WHERE uuid IN (`+ph+`) ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanClients(rows)
}

func strPlaceholders(vals []string) (string, []any) {
	ph := make([]string, 0, len(vals))
	args := make([]any, 0, len(vals))
	seen := map[string]struct{}{}
	for _, v := range vals {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		ph = append(ph, "?")
		args = append(args, v)
	}
	return strings.Join(ph, ","), args
}

func ClientByIdentity(d *sql.DB, id string) (*Client, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, sql.ErrNoRows
	}
	c, err := ClientByEmail(d, id)
	if err == nil {
		return c, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	c = &Client{}
	var en int
	err = d.QueryRow(`SELECT id,inbound_id,user_id,email,uuid,password,username,enabled,wg_dial_host FROM clients WHERE username=? ORDER BY id LIMIT 1`, id).
		Scan(&c.ID, &c.InboundID, &c.UserID, &c.Email, &c.UUID, &c.Password, &c.Username, &en, &c.WGDialHost)
	if err != nil {
		return nil, err
	}
	c.Enabled = en == 1
	return c, nil
}
