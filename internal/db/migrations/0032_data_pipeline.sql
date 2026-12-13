-- v0.7.0 stage 3 (data pipeline): probe persistence + per-minute server
-- metrics. Add-only: no existing table is touched. Probe rows are raw
-- samples (7d retention), probe_rollup_hour keeps hourly aggregates for
-- 90d, server_metrics_min keeps one row per server per minute for 30d.
CREATE TABLE IF NOT EXISTS probe_results (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  target_type TEXT NOT NULL,           -- 'node' | 'hop_inbound' | 'hop_traffic'
  target_id INTEGER NOT NULL,          -- inbound id (node/hop_inbound) or traffic-forward id (hop_traffic)
  hop_index INTEGER NOT NULL DEFAULT 0,
  ts INTEGER NOT NULL,
  ok INTEGER NOT NULL DEFAULT 0,
  latency_ms INTEGER NOT NULL DEFAULT 0,
  err TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_probe_results_target_ts ON probe_results(target_type, target_id, ts);

CREATE TABLE IF NOT EXISTS probe_rollup_hour (
  target_type TEXT NOT NULL,
  target_id INTEGER NOT NULL,
  hop_index INTEGER NOT NULL DEFAULT 0,
  hour INTEGER NOT NULL,               -- unix time of the hour start
  ok_count INTEGER NOT NULL DEFAULT 0,
  total INTEGER NOT NULL DEFAULT 0,
  avg_ms REAL NOT NULL DEFAULT 0,
  p95_ms INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (target_type, target_id, hop_index, hour)
);

CREATE TABLE IF NOT EXISTS server_metrics_min (
  server_id INTEGER NOT NULL,
  ts_min INTEGER NOT NULL,             -- unix time of the minute start
  cpu_pct REAL,                        -- NULL when the agent reports no CPU
  mem_pct REAL,
  load1 REAL,
  up_bps INTEGER NOT NULL DEFAULT 0,
  down_bps INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (server_id, ts_min)
);
