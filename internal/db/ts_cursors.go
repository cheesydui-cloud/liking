package db

import "database/sql"

// TSCursor is one persisted Tailscale billing cursor: the last exit
// counters billed for one device on one server, plus the reset
// confirmation state (a counter drop is ignored once; a second
// consecutive low reading confirms the tailscaled restart). It
// mirrors the in-memory cursor the server hub steps through; this
// table is what lets a panel restart resume billing instead of
// re-baselining (weekly scan 2026-12-21 S-04).
type TSCursor struct {
	ServerID     int64
	DeviceID     int64
	Rx           int64
	Tx           int64
	PendingReset bool
	PendingRx    int64
	PendingTx    int64
}

// LoadTSCursors returns every persisted cursor, keyed
// "serverID:deviceID" by the caller.
func LoadTSCursors(d *sql.DB) ([]TSCursor, error) {
	rows, err := d.Query(`SELECT server_id, device_id, rx, tx, pending_reset, pending_rx, pending_tx FROM ts_cursors`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TSCursor
	for rows.Next() {
		var c TSCursor
		var pr int
		if err := rows.Scan(&c.ServerID, &c.DeviceID, &c.Rx, &c.Tx, &pr, &c.PendingRx, &c.PendingTx); err != nil {
			return nil, err
		}
		c.PendingReset = pr != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

// CommitTSBilling writes one Tailscale billing batch and the cursor
// positions it produced in a single transaction. The pairing is the
// whole point: traffic without its cursor would be billed again
// after a restart (the resumed cursor still sits behind the exit
// counters), and a cursor without its traffic would skip bytes
// forever. A crash can therefore leave both or neither, never one.
func CommitTSBilling(d *sql.DB, day string, items []TrafficWrite, cursors []TSCursor) error {
	if len(items) == 0 && len(cursors) == 0 {
		return nil
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if len(items) > 0 {
		if err := writeTrafficTx(tx, d, day, items); err != nil {
			return err
		}
	}
	if len(cursors) > 0 {
		stmt, err := tx.Prepare(`INSERT INTO ts_cursors(server_id, device_id, rx, tx, pending_reset, pending_rx, pending_tx, updated_at)
			VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(server_id, device_id) DO UPDATE SET
				rx=excluded.rx, tx=excluded.tx,
				pending_reset=excluded.pending_reset,
				pending_rx=excluded.pending_rx, pending_tx=excluded.pending_tx,
				updated_at=excluded.updated_at`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		now := ClockNow(d).Unix()
		for _, c := range cursors {
			pr := 0
			if c.PendingReset {
				pr = 1
			}
			if _, err := stmt.Exec(c.ServerID, c.DeviceID, c.Rx, c.Tx, pr, c.PendingRx, c.PendingTx, now); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
