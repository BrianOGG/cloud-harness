-- Hot-path lookup indexes and removal of indexes redundant with primary keys.
-- UNIQUE(run_id, seq) already serves event sequence reads and append allocation.
DROP INDEX IF EXISTS idx_events_run;
-- PRIMARY KEY(term, source_id, kind) already serves exact term lookups.
DROP INDEX IF EXISTS idx_history_exact_term;

CREATE INDEX IF NOT EXISTS idx_scoped_grants_session_run ON scoped_grants(session_id, run_id);
CREATE INDEX IF NOT EXISTS idx_scoped_grants_run ON scoped_grants(run_id);
CREATE INDEX IF NOT EXISTS idx_model_responses_run_created ON model_responses(run_id, created_at);
CREATE INDEX IF NOT EXISTS idx_tool_batches_run ON tool_batches(run_id);
CREATE INDEX IF NOT EXISTS idx_approvals_run ON approvals(run_id);
CREATE INDEX IF NOT EXISTS idx_turns_session_created ON turns(session_id, created_at);
CREATE INDEX IF NOT EXISTS idx_runs_status_created ON runs(status, created_at);
CREATE INDEX IF NOT EXISTS idx_runs_project_session ON runs(project_id, session_id);
CREATE INDEX IF NOT EXISTS idx_events_run_type_seq ON events(run_id, type, seq DESC);
CREATE INDEX IF NOT EXISTS idx_checkpoints_run_version ON checkpoints(run_id, version DESC, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_history_exact_source ON history_exact(source_id);
CREATE INDEX IF NOT EXISTS idx_history_docs_session_created ON history_docs(session_id, created_at);
CREATE INDEX IF NOT EXISTS idx_history_docs_created ON history_docs(created_at);
