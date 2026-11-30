package sqlite

import (
	"context"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// BackfillWorkspacePaths permanently binds pre-migration sessions and runs to
// the server default they executed in. Session worktrees keep a NULL session
// path because their workspace display and execution come from the checkout.
func (db *DB) BackfillWorkspacePaths(ctx context.Context, defaultPath string) error {
	if defaultPath == "" {
		return nil
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET workspace_path=?
		WHERE workspace_path IS NULL AND NOT EXISTS (
			SELECT 1 FROM session_worktrees w WHERE w.session_id=sessions.id
		)`, defaultPath); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET workspace_path=(
			SELECT s.workspace_path FROM sessions s WHERE s.id=runs.session_id
		)
		WHERE workspace_path IS NULL AND worktree_path='' AND EXISTS (
			SELECT 1 FROM sessions s WHERE s.id=runs.session_id AND s.workspace_path IS NOT NULL
		)`); err != nil {
		return err
	}
	return tx.Commit()
}

// RecentWorkspacePaths groups non-worktree sessions by their canonical path.
func (db *DB) RecentWorkspacePaths(ctx context.Context, limit int) ([]storage.WorkspaceRecent, error) {
	if limit <= 0 {
		return []storage.WorkspaceRecent{}, nil
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT workspace_path, MAX(updated_at)
		FROM sessions
		WHERE workspace_path IS NOT NULL AND workspace_path<>'' AND NOT EXISTS (
			SELECT 1 FROM session_worktrees w WHERE w.session_id=sessions.id
		)
		GROUP BY workspace_path
		ORDER BY MAX(updated_at) DESC, workspace_path ASC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]storage.WorkspaceRecent, 0)
	for rows.Next() {
		var item storage.WorkspaceRecent
		var at string
		if err := rows.Scan(&item.Path, &at); err != nil {
			return nil, err
		}
		item.LastUsedAt, err = parseTime(at)
		if err != nil {
			return nil, err
		}
		item.LastUsedAt = item.LastUsedAt.UTC().Round(time.Second)
		out = append(out, item)
	}
	return out, rows.Err()
}
