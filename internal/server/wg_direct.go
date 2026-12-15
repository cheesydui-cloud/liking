package server

import (
	"database/sql"
	"strings"

	"liking/internal/db"
)

// settingWGDirectEnabled is the v0.13.0 gray switch for single-machine
// WireGuard. Default OFF, and it gates only the creation of new WG nodes
// (handleCreateInbound); existing nodes, subscriptions and every other
// feature are unaffected by it.
const settingWGDirectEnabled = "wg_direct_enabled"

func wgDirectEnabledSetting(d *sql.DB) bool {
	v, err := db.GetSetting(d, settingWGDirectEnabled)
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}
