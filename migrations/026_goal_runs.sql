CREATE TABLE goal_runs (
  run_id TEXT PRIMARY KEY,
  goal_id TEXT NOT NULL REFERENCES session_goals(id) ON DELETE CASCADE,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  seq INTEGER NOT NULL,
  trigger TEXT NOT NULL CHECK(trigger IN ('start','continue','user','wrap_up')),
  goal_version INTEGER NOT NULL,
  objective_hash TEXT NOT NULL DEFAULT '',
  accounted INTEGER NOT NULL DEFAULT 0,
  outcome TEXT NOT NULL DEFAULT '',
  report_status TEXT NOT NULL DEFAULT '',
  report_summary TEXT NOT NULL DEFAULT '',
  report_blocker TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  UNIQUE(goal_id, seq)
);
CREATE INDEX goal_runs_goal ON goal_runs(goal_id, seq);
CREATE INDEX goal_runs_session ON goal_runs(session_id, seq);
