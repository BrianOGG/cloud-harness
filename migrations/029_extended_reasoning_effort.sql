-- Rebuild session_preferences to allow extended reasoning effort levels
-- ('minimal', 'xhigh', 'max') without mutating applied migration 013.
CREATE TABLE session_preferences_extended_effort (
  session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
  approval_mode TEXT NOT NULL DEFAULT 'ask' CHECK (approval_mode IN ('ask', 'safe', 'workspace-write', 'full-auto')),
  model_id TEXT NOT NULL DEFAULT '',
  reasoning_effort TEXT NOT NULL DEFAULT 'default' CHECK (reasoning_effort IN ('default', 'off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max')),
  updated_at TEXT NOT NULL
);

INSERT INTO session_preferences_extended_effort(session_id, approval_mode, model_id, reasoning_effort, updated_at)
SELECT session_id, approval_mode, model_id, reasoning_effort, updated_at FROM session_preferences;

DROP TABLE session_preferences;
ALTER TABLE session_preferences_extended_effort RENAME TO session_preferences;
