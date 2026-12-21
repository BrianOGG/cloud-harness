-- Host-local preferences and outgoing peer configuration.
CREATE TABLE bot_settings (
    id TEXT PRIMARY KEY,
    value BLOB NOT NULL
);
-- A published message belongs to its originating run. Replaying a tool call
-- or refreshing a remote task updates the same card in the same position.
CREATE TABLE bot_feed (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    body BLOB NOT NULL,
    pending INTEGER NOT NULL
);
CREATE INDEX bot_feed_run ON bot_feed(run_id,created_at,id);
CREATE INDEX bot_feed_pending ON bot_feed(pending) WHERE pending=1;

-- Atomically record acceptance with the first run. A retry after deletion
-- must never re-execute the delegated operation.
CREATE TRIGGER bot_job_receipt AFTER INSERT ON runs
WHEN NEW.session_id GLOB 'ses_job_*' AND NEW.id='run_' || substr(NEW.session_id,9)
BEGIN
  INSERT INTO bot_settings(id,value) VALUES('accepted:' || substr(NEW.session_id,9),NEW.id);
END;
