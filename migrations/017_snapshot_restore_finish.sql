-- A pre-rewind tree alone cannot date the last filesystem write.
ALTER TABLE workspace_snapshots ADD COLUMN restore_finished_at TEXT NOT NULL DEFAULT '';
