-- Allow archiving sessions without deleting their history.
ALTER TABLE sessions ADD COLUMN archived_at TEXT;

CREATE INDEX idx_sessions_archived_updated ON sessions(archived_at, updated_at DESC);
