-- v0.11.0 (optimization #5/#7): retention support tables.
--
-- traffic_monthly holds per-(user, inbound, month) rollups of
-- traffic_daily. CleanupPipeline folds every month older than the
-- 13-month daily-detail window into this table before deleting the
-- daily rows, so lifetime totals (server / inbound / per-user) stay
-- exact while the daily table — and every backup snapshot that embeds
-- it — stays bounded.
CREATE TABLE IF NOT EXISTS traffic_monthly (
  user_id INTEGER NOT NULL,
  inbound_id INTEGER NOT NULL,
  month TEXT NOT NULL,
  up INTEGER NOT NULL DEFAULT 0,
  down INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (user_id, inbound_id, month)
);

-- pipeline_state is a tiny key/value store for data-pipeline
-- bookkeeping (the probe rollup watermark, prune statistics). It is
-- deliberately separate from the admin-facing settings table.
CREATE TABLE IF NOT EXISTS pipeline_state (
  key TEXT PRIMARY KEY,
  value INTEGER NOT NULL DEFAULT 0
);
