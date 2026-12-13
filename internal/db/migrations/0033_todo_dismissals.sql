-- v0.8.1: duty-desk todo dismissals ("mark as handled"). A dismissal
-- silences one rule only for the exact object set captured in the
-- fingerprint (rule key + sorted matching object ids). When a new
-- object matches the same rule the fingerprint changes and the todo
-- reappears, so a dismissal can never swallow a genuinely new problem.
CREATE TABLE IF NOT EXISTS todo_dismissals (
  rule_key TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  text TEXT NOT NULL DEFAULT '',
  dismissed_at INTEGER NOT NULL,
  PRIMARY KEY (rule_key, fingerprint)
);
