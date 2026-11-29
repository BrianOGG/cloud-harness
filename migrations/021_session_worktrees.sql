-- A session owns its checkout independently of run/snapshot retention.
CREATE TABLE session_worktrees (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    base_sha TEXT NOT NULL,
    branch TEXT NOT NULL,
    path TEXT NOT NULL UNIQUE,
    state TEXT NOT NULL CHECK (state IN ('ready', 'retained', 'merged', 'discarded')),
    test_result TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_session_worktree_active_runs ON runs(workspace_id)
    WHERE status NOT IN ('COMPLETED', 'CANCELLED', 'FAILED');
