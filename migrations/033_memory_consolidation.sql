-- M3 long-term memory consolidation. Existing memories remain active and keep
-- their provenance; archiving is always a soft, reversible state transition.
ALTER TABLE project_memories ADD COLUMN status TEXT NOT NULL DEFAULT 'active'
  CHECK (status IN ('active', 'archived'));
ALTER TABLE project_memories ADD COLUMN last_hit_at TEXT NOT NULL DEFAULT '';
ALTER TABLE project_memories ADD COLUMN archive_reason TEXT NOT NULL DEFAULT '';

-- The trigram tokenizer supports substring recall for Chinese and identifiers.
-- Recall also uses a bounded substring fallback for one/two-character terms,
-- which are shorter than SQLite's trigram tokens.
CREATE VIRTUAL TABLE project_memories_fts USING fts5(
  id UNINDEXED,
  content,
  tokenize = 'trigram'
);

INSERT INTO project_memories_fts(id, content)
SELECT id, content FROM project_memories;

CREATE TRIGGER project_memories_fts_insert
AFTER INSERT ON project_memories BEGIN
  INSERT INTO project_memories_fts(id, content) VALUES (new.id, new.content);
END;

CREATE TRIGGER project_memories_fts_delete
AFTER DELETE ON project_memories BEGIN
  DELETE FROM project_memories_fts WHERE id = old.id;
END;

CREATE TRIGGER project_memories_fts_update
AFTER UPDATE OF id, content ON project_memories BEGIN
  DELETE FROM project_memories_fts WHERE id = old.id;
  INSERT INTO project_memories_fts(id, content) VALUES (new.id, new.content);
END;

CREATE INDEX idx_project_memories_status_recent
  ON project_memories(status, scope, project_id, pinned DESC, updated_at DESC, id DESC);

-- Preview and apply work is durable. A preview never mutates project_memories;
-- apply records an atomic, auditable result on the same consolidation job.
CREATE TABLE memory_jobs (
  id TEXT PRIMARY KEY,
  scope TEXT NOT NULL CHECK (scope IN ('all', 'global', 'project')),
  project_id TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL DEFAULT 'preview' CHECK (kind IN ('preview', 'apply')),
  status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'done', 'failed', 'applied')),
  attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  preview_json TEXT NOT NULL DEFAULT '{"operations":[]}',
  result_json TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  CHECK (scope <> 'project' OR project_id <> '')
);

CREATE INDEX idx_memory_jobs_scope_status
  ON memory_jobs(scope, project_id, status, created_at DESC, id DESC);
CREATE INDEX idx_memory_jobs_status_created
  ON memory_jobs(status, created_at DESC, id DESC);

-- Concurrent manual/automatic triggers reuse one in-flight preview per scope.
CREATE UNIQUE INDEX idx_memory_jobs_open_preview
  ON memory_jobs(scope, project_id)
  WHERE kind = 'preview' AND status IN ('pending', 'running');
