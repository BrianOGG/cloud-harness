-- Record the exact path before writing a tool image. A healthy invocation
-- replaces the intent with the committed artifact row in its normal transaction.
CREATE TABLE tool_image_staging (
  storage_key TEXT PRIMARY KEY,
  run_id TEXT NOT NULL,
  invocation_id TEXT NOT NULL,
  started_at TEXT NOT NULL
);
CREATE INDEX idx_tool_image_staging_time ON tool_image_staging(started_at);
