-- Tool-produced images live as files outside the workspace and event log.
-- Rows here carry only the metadata needed to scope, serve, and prune them.
CREATE TABLE tool_image_artifacts (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL REFERENCES runs(id),
  invocation_id TEXT NOT NULL REFERENCES tool_invocations(id),
  sha256 TEXT NOT NULL,
  media_type TEXT NOT NULL,
  width INTEGER NOT NULL CHECK (width > 0),
  height INTEGER NOT NULL CHECK (height > 0),
  size_bytes INTEGER NOT NULL CHECK (size_bytes > 0),
  storage_key TEXT NOT NULL UNIQUE,
  created_at TEXT NOT NULL,
  UNIQUE(run_id, invocation_id, sha256)
);
CREATE INDEX idx_tool_image_artifacts_run ON tool_image_artifacts(run_id, id);
CREATE INDEX idx_tool_image_artifacts_sha ON tool_image_artifacts(run_id, sha256);
