CREATE TABLE session_goals (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  objective TEXT NOT NULL,
  success_criteria TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL CHECK(status IN ('active','paused','waiting','blocked','budget_limited','complete','cleared')),
  max_turns INTEGER NOT NULL,
  max_seconds INTEGER NOT NULL,
  max_tokens INTEGER NOT NULL,
  turns_used INTEGER NOT NULL DEFAULT 0,
  seconds_used INTEGER NOT NULL DEFAULT 0,
  tokens_used INTEGER NOT NULL DEFAULT 0,
  blocker_streak INTEGER NOT NULL DEFAULT 0,
  last_blocker TEXT NOT NULL DEFAULT '',
  last_run_id TEXT NOT NULL DEFAULT '',
  last_verdict TEXT NOT NULL DEFAULT '',
  pause_reason TEXT NOT NULL DEFAULT '',
  version INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX session_goal_open ON session_goals(session_id) WHERE status NOT IN ('complete','cleared');
CREATE INDEX session_goal_status ON session_goals(status);
