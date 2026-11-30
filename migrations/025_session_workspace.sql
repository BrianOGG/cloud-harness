-- Sessions can execute in an operator-selected workspace directory. The path
-- is nullable so pre-migration rows and isolated-worktree sessions retain
-- their legacy meaning; readers fall back to the server default for NULL.
ALTER TABLE sessions ADD COLUMN workspace_path TEXT;
ALTER TABLE runs ADD COLUMN workspace_path TEXT;

CREATE INDEX idx_sessions_workspace_recent ON sessions(workspace_path, updated_at);
