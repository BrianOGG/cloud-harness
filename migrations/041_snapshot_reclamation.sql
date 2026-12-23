-- Snapshot refs outlive their database rows until the workspace can be opened.
CREATE TABLE snapshot_reclamation (
  id TEXT PRIMARY KEY,
  workspace_id TEXT NOT NULL,
  workspace_path TEXT NOT NULL,
  tree_oid TEXT NOT NULL
);
