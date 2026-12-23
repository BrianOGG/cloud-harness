package sqlite

import (
	"context"
	"database/sql"

	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func enqueuePrunedSnapshots(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
		INSERT OR REPLACE INTO snapshot_reclamation(id, workspace_id, workspace_path, tree_oid)
		SELECT id, workspace_id, workspace_path, tree_oid
		FROM workspace_snapshots WHERE id IN (SELECT id FROM _prune_snapshot_ids)`)
	return err
}

// PendingSnapshotReclamation lists the exact refs affected by prior prune
// transactions, without assuming files can be reached from the DB host.
func (db *DB) PendingSnapshotReclamation(ctx context.Context) ([]storage.WorkspaceSnapshot, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT q.id, q.workspace_id, q.workspace_path, q.tree_oid
		FROM snapshot_reclamation q
		WHERE NOT EXISTS (SELECT 1 FROM workspace_snapshots live WHERE live.id = q.id)
		ORDER BY q.workspace_id, q.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []storage.WorkspaceSnapshot
	for rows.Next() {
		var rec storage.WorkspaceSnapshot
		if err := rows.Scan(&rec.ID, &rec.WorkspaceID, &rec.WorkspacePath, &rec.TreeOID); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// FinishSnapshotReclamation acknowledges only the records actually reclaimed.
// New entries produced by another pruning transaction stay queued.
func (db *DB) FinishSnapshotReclamation(ctx context.Context, records []storage.WorkspaceSnapshot) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, rec := range records {
		if _, err := tx.ExecContext(ctx, `DELETE FROM snapshot_reclamation
			WHERE id=? AND workspace_id=? AND workspace_path=? AND tree_oid=?`,
			rec.ID, rec.WorkspaceID, rec.WorkspacePath, rec.TreeOID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
