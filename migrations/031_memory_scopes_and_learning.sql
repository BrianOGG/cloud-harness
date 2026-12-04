-- Rebuild project_memories to support global (cross-project user preferences,
-- constraints, and learned habits) alongside project-scoped memories, plus
-- auto-learning origin, pinning, and hit counts without mutating migration 015.
CREATE TABLE project_memories_v2 (
  id TEXT PRIMARY KEY,
  scope TEXT NOT NULL DEFAULT 'project' CHECK (scope IN ('global', 'project')),
  project_id TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL CHECK (kind IN ('preference', 'constraint', 'fact', 'decision', 'lesson')),
  content TEXT NOT NULL CHECK (length(content) BETWEEN 1 AND 500),
  origin TEXT NOT NULL DEFAULT 'manual' CHECK (origin IN ('manual', 'auto')),
  pinned INTEGER NOT NULL DEFAULT 0 CHECK (pinned IN (0, 1)),
  hit_count INTEGER NOT NULL DEFAULT 0,
  -- Keep provenance even if the underlying conversation or run is later pruned.
  source_session_id TEXT NOT NULL DEFAULT '',
  source_run_id TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL,
  CHECK ((scope = 'global' AND project_id = '') OR (scope = 'project' AND project_id <> ''))
);

INSERT INTO project_memories_v2(
  id, scope, project_id, kind, content, origin, pinned, hit_count, source_session_id, source_run_id, updated_at
)
SELECT
  id, 'project', project_id, kind, content, 'manual', 0, 0, source_session_id, source_run_id, updated_at
FROM project_memories;

DROP TABLE project_memories;
ALTER TABLE project_memories_v2 RENAME TO project_memories;

CREATE INDEX idx_project_memories_recent
  ON project_memories(scope, project_id, pinned DESC, updated_at DESC, id DESC);
