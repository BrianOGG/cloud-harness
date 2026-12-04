-- Extend recoverable post-hoc jobs to multi-turn session compaction. Existing
-- rows are turn summaries and keep their retry/status behavior.
ALTER TABLE summary_jobs ADD COLUMN kind TEXT NOT NULL DEFAULT 'turn'
  CHECK (kind IN ('turn', 'compact'));
ALTER TABLE summary_jobs ADD COLUMN result TEXT NOT NULL DEFAULT '';

-- A session may have only one compact job that has not completed. Failed jobs
-- remain open until retried or explicitly superseded after completion.
CREATE UNIQUE INDEX idx_summary_jobs_open_compact
  ON summary_jobs(session_id)
  WHERE kind = 'compact' AND status <> 'done';
CREATE INDEX idx_summary_jobs_kind_status
  ON summary_jobs(kind, status, created_at);
