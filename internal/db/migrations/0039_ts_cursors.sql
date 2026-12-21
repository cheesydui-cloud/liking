-- Tailscale billing cursors, persisted (weekly scan 2026-12-21 S-04).
--
-- Before this migration the per-device billing cursors lived only in
-- Hub memory: a panel restart re-baselined every device, silently
-- dropping all TS traffic accrued since the last billed frame (the
-- whole downtime, not one stats tick). The cursor now lives here and
-- is written in the same transaction as the traffic batch it
-- produced, so a restart resumes exactly where billing stopped:
-- nothing counted twice, nothing dropped.
--
-- This is derived state, not user data: backup restore wipes it
-- (like stats_frames), because the restored traffic totals belong to
-- an older point in time than the exit counters do — resuming from a
-- stale cursor against rolled-back totals would double-count.
CREATE TABLE IF NOT EXISTS ts_cursors (
    server_id     INTEGER NOT NULL,
    device_id     INTEGER NOT NULL,
    rx            INTEGER NOT NULL DEFAULT 0,
    tx            INTEGER NOT NULL DEFAULT 0,
    pending_reset INTEGER NOT NULL DEFAULT 0,
    pending_rx    INTEGER NOT NULL DEFAULT 0,
    pending_tx    INTEGER NOT NULL DEFAULT 0,
    updated_at    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (server_id, device_id)
);
