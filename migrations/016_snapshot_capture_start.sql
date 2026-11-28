-- Older records only timestamped the completed tree.
ALTER TABLE workspace_snapshots ADD COLUMN capture_started_at TEXT NOT NULL DEFAULT '';
