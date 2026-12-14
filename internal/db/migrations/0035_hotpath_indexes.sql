-- v0.11.0 (optimization #1): the billing hot path looks clients up by
-- email, then by username, for every stats sample, and neither column
-- had an index — each lookup was a full scan of the clients table.
-- traffic_daily's primary key starts with day, so per-user catch-up
-- scans (WireGuard wgCatchUp) could not use it either; this index
-- serves (user_id, inbound_id) lookups directly.
CREATE INDEX IF NOT EXISTS idx_clients_email ON clients(email);
CREATE INDEX IF NOT EXISTS idx_clients_username ON clients(username);
CREATE INDEX IF NOT EXISTS idx_traffic_daily_user_inbound ON traffic_daily(user_id, inbound_id);
