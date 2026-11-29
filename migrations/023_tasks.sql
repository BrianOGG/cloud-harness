CREATE TABLE skill_schedules (
    id TEXT PRIMARY KEY,
    workspace TEXT NOT NULL,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    skill TEXT NOT NULL,
    prompt TEXT NOT NULL,
    minutes INTEGER NOT NULL CHECK(minutes BETWEEN 1 AND 525600),
    paused INTEGER NOT NULL DEFAULT 0,
    next_at INTEGER NOT NULL,
    last_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX skill_schedule_due ON skill_schedules(workspace, paused, next_at);

-- Reserve an ID before calling the manager. Reads join to the ordinary run,
-- including after a crash between run creation and dispatch acknowledgement.
CREATE TABLE skill_occurrences (
    run_id TEXT PRIMARY KEY,
    schedule_id TEXT NOT NULL REFERENCES skill_schedules(id) ON DELETE CASCADE,
    skill TEXT NOT NULL,
    due_at INTEGER NOT NULL,
    started_at INTEGER NOT NULL,
    state TEXT NOT NULL,
    UNIQUE(schedule_id, due_at)
);
CREATE INDEX skill_occurrences_inbox ON skill_occurrences(schedule_id, started_at DESC);
CREATE TRIGGER prune_skill_occurrence AFTER DELETE ON runs BEGIN
    DELETE FROM skill_occurrences WHERE run_id = OLD.id;
END;

CREATE TABLE github_work (
    id TEXT PRIMARY KEY,
    workspace TEXT NOT NULL,
    repo TEXT NOT NULL,
    issue INTEGER NOT NULL CHECK(issue > 0),
    session_id TEXT REFERENCES sessions(id) ON DELETE CASCADE,
    run_id TEXT NOT NULL DEFAULT '',
    pr INTEGER NOT NULL DEFAULT 0,
    publishing INTEGER NOT NULL DEFAULT 0,
    UNIQUE(workspace, repo, issue)
);
