-- v0.10.1 (T-01): stats frame idempotency records. When an agent's
-- stats_ack is lost after the traffic batch committed, the agent
-- re-delivers the identical frame; the panel inserts the frame's ID
-- in the same transaction as the traffic writes, so a frame that is
-- already recorded here is acked without being billed a second time.
-- Rows are pruned after 72 hours by CleanupPipeline; an agent only
-- re-delivers within its ack/recovery window, far inside that.
CREATE TABLE IF NOT EXISTS stats_frames (
  server_id INTEGER NOT NULL,
  frame_id TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (server_id, frame_id)
);
CREATE INDEX IF NOT EXISTS idx_stats_frames_created ON stats_frames(created_at);
