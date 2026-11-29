CREATE TABLE run_images (
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    sha256 TEXT NOT NULL,
    data BLOB NOT NULL,
    PRIMARY KEY (run_id, sha256)
);

ALTER TABLE runs ADD COLUMN plan_mode INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN plan_source_run_id TEXT NOT NULL DEFAULT '';
UPDATE runs SET plan_mode = 1 WHERE id IN (SELECT run_id FROM events WHERE type = 'plan.mode');
