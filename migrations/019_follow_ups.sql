CREATE TABLE follow_ups (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  id TEXT NOT NULL,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  mode TEXT NOT NULL CHECK (mode IN ('steer','next')),
  content TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending','starting','applied','dispatched','cancelled','missed','failed')),
  revision INTEGER NOT NULL DEFAULT 1,
  workspace TEXT NOT NULL,
  worktree INTEGER NOT NULL,
  reserved_run_id TEXT NOT NULL UNIQUE,
  claim TEXT NOT NULL DEFAULT '',
  claim_until TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT '',
  UNIQUE(session_id, run_id, id)
);
CREATE INDEX follow_up_run ON follow_ups(run_id, status, mode, seq);
CREATE INDEX follow_up_queue ON follow_ups(status, mode, workspace, worktree, seq);
CREATE INDEX follow_up_session ON follow_ups(session_id, seq);

-- An input arriving after the last model boundary stays visible as undelivered.
CREATE TRIGGER follow_up_terminal AFTER UPDATE OF status ON runs
WHEN NEW.status IN ('COMPLETED','FAILED','CANCELLED') BEGIN
  UPDATE follow_ups SET status='missed', revision=revision+1
    WHERE run_id=NEW.id AND mode='steer' AND status='pending';
END;
