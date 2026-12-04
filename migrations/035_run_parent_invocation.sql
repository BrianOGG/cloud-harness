ALTER TABLE runs ADD COLUMN parent_invocation_id TEXT NOT NULL DEFAULT '';

CREATE INDEX idx_runs_parent_invocation ON runs(parent_run_id, parent_invocation_id);
