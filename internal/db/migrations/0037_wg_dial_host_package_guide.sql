-- v0.14.0 (WG rework phase 2): per-user WireGuard endpoint override and
-- the user-visible package guide.
--
-- clients.wg_dial_host is the user's own front/relay address for one
-- WireGuard node (host or host:port, empty = use the instance's public
-- address). Admin and the user write the same column; subscription
-- generation reads it live, so a refresh never wipes it.
ALTER TABLE clients ADD COLUMN wg_dial_host TEXT NOT NULL DEFAULT '';

-- packages.user_guide is the usage instructions shown to the package's
-- users (portal + the header comment block of generated .conf files).
-- It is strictly separate from packages.remark, which stays admin-only
-- and must never reach any user-facing output.
ALTER TABLE packages ADD COLUMN user_guide TEXT NOT NULL DEFAULT '';
