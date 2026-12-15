package db

import (
	"database/sql"
	"strings"
)

// Tailscale (v0.15.0) identity maps: ts_users / ts_devices, migration
// 0038. The structs mirror the tables one-to-one; all Headscale-side
// state changes flow through the server package's sync loop, these
// are plain storage helpers.

type TSUser struct {
	UserID        int64
	HSUserID      int64
	HSName        string
	DesktopKey    string
	DesktopKeyExp int64
	Notice        string
	CreatedAt     int64
	UpdatedAt     int64
}

type TSDevice struct {
	ID           int64
	UserID       int64
	HSNodeID     string
	NodeKey      string
	Name         string
	TailnetIP    string
	Online       bool
	Expired      bool
	LastSeen     int64
	RegisteredAt int64
	CreatedAt    int64
	UpdatedAt    int64
}

func GetTSUser(d *sql.DB, userID int64) (*TSUser, error) {
	u := &TSUser{}
	err := d.QueryRow(`SELECT user_id,hs_user_id,hs_name,desktop_key,desktop_key_exp,notice,created_at,updated_at FROM ts_users WHERE user_id=?`, userID).
		Scan(&u.UserID, &u.HSUserID, &u.HSName, &u.DesktopKey, &u.DesktopKeyExp, &u.Notice, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func UpsertTSUser(d *sql.DB, u *TSUser) error {
	ts := now()
	if u.CreatedAt == 0 {
		u.CreatedAt = ts
	}
	u.UpdatedAt = ts
	_, err := d.Exec(`INSERT INTO ts_users(user_id,hs_user_id,hs_name,desktop_key,desktop_key_exp,notice,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET hs_user_id=excluded.hs_user_id, hs_name=excluded.hs_name,
			desktop_key=excluded.desktop_key, desktop_key_exp=excluded.desktop_key_exp,
			notice=excluded.notice, updated_at=excluded.updated_at`,
		u.UserID, u.HSUserID, u.HSName, u.DesktopKey, u.DesktopKeyExp, u.Notice, u.CreatedAt, u.UpdatedAt)
	return err
}

func SetTSUserNotice(d *sql.DB, userID int64, notice string) error {
	_, err := d.Exec(`UPDATE ts_users SET notice=?, updated_at=? WHERE user_id=?`, notice, now(), userID)
	return err
}

func ListTSUsers(d *sql.DB) ([]*TSUser, error) {
	rows, err := d.Query(`SELECT user_id,hs_user_id,hs_name,desktop_key,desktop_key_exp,notice,created_at,updated_at FROM ts_users ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*TSUser
	for rows.Next() {
		u := &TSUser{}
		if err := rows.Scan(&u.UserID, &u.HSUserID, &u.HSName, &u.DesktopKey, &u.DesktopKeyExp, &u.Notice, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func scanTSDevice(rows *sql.Rows) (*TSDevice, error) {
	dv := &TSDevice{}
	var on, exp int
	err := rows.Scan(&dv.ID, &dv.UserID, &dv.HSNodeID, &dv.NodeKey, &dv.Name, &dv.TailnetIP, &on, &exp, &dv.LastSeen, &dv.RegisteredAt, &dv.CreatedAt, &dv.UpdatedAt)
	if err != nil {
		return nil, err
	}
	dv.Online = on == 1
	dv.Expired = exp == 1
	return dv, nil
}

const tsDeviceCols = `id,user_id,hs_node_id,node_key,name,tailnet_ip,online,expired,last_seen,registered_at,created_at,updated_at`

func ListTSDevicesByUser(d *sql.DB, userID int64) ([]*TSDevice, error) {
	rows, err := d.Query(`SELECT `+tsDeviceCols+` FROM ts_devices WHERE user_id=? ORDER BY registered_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*TSDevice
	for rows.Next() {
		dv, err := scanTSDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, dv)
	}
	return out, rows.Err()
}

func ListTSDevices(d *sql.DB) ([]*TSDevice, error) {
	rows, err := d.Query(`SELECT ` + tsDeviceCols + ` FROM ts_devices ORDER BY user_id, registered_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*TSDevice
	for rows.Next() {
		dv, err := scanTSDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, dv)
	}
	return out, rows.Err()
}

func GetTSDevice(d *sql.DB, id int64) (*TSDevice, error) {
	rows, err := d.Query(`SELECT `+tsDeviceCols+` FROM ts_devices WHERE id=?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, sql.ErrNoRows
	}
	return scanTSDevice(rows)
}

// TSDeviceByNodeKey resolves the exit agent's status view (node
// public key) to a device row. The key is the stable identity; the
// Headscale node id can be renumbered by a control-side rebuild.
func TSDeviceByNodeKey(d *sql.DB, nodeKey string) (*TSDevice, error) {
	nodeKey = strings.TrimSpace(nodeKey)
	if nodeKey == "" {
		return nil, sql.ErrNoRows
	}
	rows, err := d.Query(`SELECT `+tsDeviceCols+` FROM ts_devices WHERE node_key=?`, nodeKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, sql.ErrNoRows
	}
	return scanTSDevice(rows)
}

func TSDeviceByHSNodeID(d *sql.DB, hsNodeID string) (*TSDevice, error) {
	hsNodeID = strings.TrimSpace(hsNodeID)
	if hsNodeID == "" {
		return nil, sql.ErrNoRows
	}
	rows, err := d.Query(`SELECT `+tsDeviceCols+` FROM ts_devices WHERE hs_node_id=?`, hsNodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, sql.ErrNoRows
	}
	return scanTSDevice(rows)
}

// UpsertTSDevice inserts or refreshes one device row, keyed by the
// Headscale node id when present, else by node key.
func UpsertTSDevice(d *sql.DB, dv *TSDevice) error {
	ts := now()
	if dv.CreatedAt == 0 {
		dv.CreatedAt = ts
	}
	dv.UpdatedAt = ts
	on, exp := 0, 0
	if dv.Online {
		on = 1
	}
	if dv.Expired {
		exp = 1
	}
	var existing int64
	var err error
	if dv.HSNodeID != "" {
		err = d.QueryRow(`SELECT id FROM ts_devices WHERE hs_node_id=?`, dv.HSNodeID).Scan(&existing)
	} else if dv.NodeKey != "" {
		err = d.QueryRow(`SELECT id FROM ts_devices WHERE node_key=?`, dv.NodeKey).Scan(&existing)
	} else {
		err = sql.ErrNoRows
	}
	if err == nil && existing > 0 {
		_, err = d.Exec(`UPDATE ts_devices SET user_id=?, node_key=?, name=?, tailnet_ip=?, online=?, expired=?, last_seen=?, registered_at=?, updated_at=? WHERE id=?`,
			dv.UserID, dv.NodeKey, dv.Name, dv.TailnetIP, on, exp, dv.LastSeen, dv.RegisteredAt, ts, existing)
		dv.ID = existing
		return err
	}
	res, err := d.Exec(`INSERT INTO ts_devices(user_id,hs_node_id,node_key,name,tailnet_ip,online,expired,last_seen,registered_at,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		dv.UserID, dv.HSNodeID, dv.NodeKey, dv.Name, dv.TailnetIP, on, exp, dv.LastSeen, dv.RegisteredAt, dv.CreatedAt, ts)
	if err != nil {
		return err
	}
	dv.ID, _ = res.LastInsertId()
	return nil
}

func UpdateTSDevice(d *sql.DB, dv *TSDevice) error {
	on, exp := 0, 0
	if dv.Online {
		on = 1
	}
	if dv.Expired {
		exp = 1
	}
	_, err := d.Exec(`UPDATE ts_devices SET user_id=?, hs_node_id=?, node_key=?, name=?, tailnet_ip=?, online=?, expired=?, last_seen=?, registered_at=?, updated_at=? WHERE id=?`,
		dv.UserID, dv.HSNodeID, dv.NodeKey, dv.Name, dv.TailnetIP, on, exp, dv.LastSeen, dv.RegisteredAt, now(), dv.ID)
	return err
}

func DeleteTSDevice(d *sql.DB, id int64) error {
	_, err := d.Exec(`DELETE FROM ts_devices WHERE id=?`, id)
	return err
}

// TSInboundOnServer returns the server's Tailscale inbound, if any.
// Phase 1 allows at most one per server (TailscaleConflict), so a
// single row is the whole answer; billing keys off it.
func TSInboundOnServer(d *sql.DB, serverID int64) (*Inbound, error) {
	ids, err := queryIDs(d, `SELECT id FROM inbounds WHERE server_id=? AND profile='tailscale' ORDER BY id LIMIT 1`, serverID)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return GetInbound(d, ids[0])
}

// UserHasTSAccess reports whether the user currently holds at least
// one enabled client on any Tailscale inbound — the entitlement the
// sync loop enforces on the control side. Client.Enabled already
// folds in package state, user expiry and quota via ProvisionUser.
func UserHasTSAccess(d *sql.DB, userID int64) (bool, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM clients c JOIN inbounds i ON i.id=c.inbound_id
		WHERE c.user_id=? AND c.enabled=1 AND i.profile='tailscale'`, userID).Scan(&n)
	return n > 0, err
}
