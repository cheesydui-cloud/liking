-- v0.15.0 (Tailscale phase 1): Headscale identity maps.
--
-- ts_users is one row per panel user who has ever been provisioned on
-- the panel's Headscale: the Headscale-side user id (API calls address
-- users by numeric id, not name), plus the user's current desktop
-- pre-auth key. Pre-auth keys are shown by Headscale exactly once at
-- creation and stored bcrypt-hashed there, so the panel must keep the
-- one copy it issued; it is the user's own credential, returned only
-- to that user (their desktop command), never to anyone else and
-- never logged.
CREATE TABLE IF NOT EXISTS ts_users (
    user_id         INTEGER PRIMARY KEY,
    hs_user_id      INTEGER NOT NULL DEFAULT 0,
    hs_name         TEXT    NOT NULL DEFAULT '',
    desktop_key     TEXT    NOT NULL DEFAULT '',
    desktop_key_exp INTEGER NOT NULL DEFAULT 0,
    notice          TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL DEFAULT 0,
    updated_at      INTEGER NOT NULL DEFAULT 0
);

-- ts_devices is one row per registered tailnet device of a panel
-- user. hs_node_id is the Headscale numeric node id (as text);
-- node_key is the device's node public key ("nodekey:…"), the stable
-- join key between the Headscale API view and the exit agent's
-- `tailscale status` view. expired records that the panel has expired
-- the node on the control side (disable/expiry/over-limit); an
-- expired device cannot be revived, the user re-registers.
CREATE TABLE IF NOT EXISTS ts_devices (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL,
    hs_node_id    TEXT    NOT NULL DEFAULT '',
    node_key      TEXT    NOT NULL DEFAULT '',
    name          TEXT    NOT NULL DEFAULT '',
    tailnet_ip    TEXT    NOT NULL DEFAULT '',
    online        INTEGER NOT NULL DEFAULT 0,
    expired       INTEGER NOT NULL DEFAULT 0,
    last_seen     INTEGER NOT NULL DEFAULT 0,
    registered_at INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL DEFAULT 0,
    updated_at    INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_ts_devices_hs_node ON ts_devices(hs_node_id) WHERE hs_node_id != '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_ts_devices_node_key ON ts_devices(node_key) WHERE node_key != '';
CREATE INDEX IF NOT EXISTS idx_ts_devices_user ON ts_devices(user_id);
