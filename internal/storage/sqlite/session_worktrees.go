package sqlite

import (
	"context"
	"database/sql"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func (db *DB) createIsolatedSession(ctx context.Context, s storage.Session) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "INSERT INTO sessions(id, created_at, updated_at) VALUES(?,?,?)", s.ID, formatTime(s.CreatedAt), formatTime(s.UpdatedAt)); err != nil {
		return err
	}
	if s.WorkspacePath != "" {
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET workspace_path=? WHERE id=?", s.WorkspacePath, s.ID); err != nil {
			return err
		}
	}
	w := s.Worktree
	if _, err := tx.ExecContext(ctx, "INSERT INTO session_worktrees(session_id,base_sha,branch,path,state) VALUES(?,?,?,?,?)", s.ID, w.BaseSHA, w.Branch, w.Path, w.State); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) WorkspaceActive(ctx context.Context, workspaceID string) (bool, error) {
	var active bool
	err := db.sql.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM runs WHERE workspace_id = ? AND status NOT IN ('COMPLETED','CANCELLED','FAILED'))", workspaceID).Scan(&active)
	return active, err
}

func (db *DB) SetSessionWorktreeState(ctx context.Context, id, state string) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, "UPDATE session_worktrees SET state = ? WHERE session_id = ? AND state IN ('ready','retained')", state, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return domain.E(domain.CodeConflict, "会话工作树状态已改变")
	}
	if state == "discarded" || state == "merged" {
		if _, err := tx.ExecContext(ctx, "UPDATE follow_ups SET status='failed',detail='此工作树已结束',claim='',claim_until='',revision=revision+1 WHERE session_id=? AND mode='next' AND status IN ('pending','starting')", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE runs SET worktree_state = ?, version = version + 1 WHERE session_id = ? AND worktree_path = (SELECT path FROM session_worktrees WHERE session_id = ?)", state, id, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *DB) SetSessionWorktreeTest(ctx context.Context, id, result string) error {
	_, err := db.sql.ExecContext(ctx, "UPDATE session_worktrees SET test_result = ? WHERE session_id = ?", result, id)
	return err
}

func (db *DB) GetSession(ctx context.Context, id string) (storage.Session, error) {
	var s storage.Session
	var created, updated string
	var workspacePath, archivedAt, base, branch, path, state, result sql.NullString
	err := db.sql.QueryRowContext(ctx, `SELECT s.id,s.created_at,s.updated_at,s.workspace_path,s.archived_at,w.base_sha,w.branch,w.path,w.state,w.test_result
		FROM sessions s LEFT JOIN session_worktrees w ON w.session_id = s.id WHERE s.id = ?`, id).Scan(&s.ID, &created, &updated, &workspacePath, &archivedAt, &base, &branch, &path, &state, &result)
	if err != nil {
		return s, mapErr(err, id, db.path)
	}
	if workspacePath.Valid {
		s.WorkspacePath = workspacePath.String
	}
	s.CreatedAt, _ = parseTime(created)
	s.UpdatedAt, _ = parseTime(updated)
	if archivedAt.Valid && archivedAt.String != "" {
		if t, parseErr := parseTime(archivedAt.String); parseErr == nil {
			s.ArchivedAt = &t
		}
	}
	if path.Valid {
		s.Worktree = &storage.SessionWorktree{BaseSHA: base.String, Branch: branch.String, Path: path.String, State: state.String, TestResult: result.String}
	}
	return s, nil
}

// BindNewSessionWorktree only attaches a checkout before the first turn.
func (db *DB) BindNewSessionWorktree(ctx context.Context, id string, w storage.SessionWorktree) error {
	res, err := db.sql.ExecContext(ctx, `INSERT INTO session_worktrees(session_id,base_sha,branch,path,state)
 SELECT id,?,?,?,'ready' FROM sessions WHERE id=? AND NOT EXISTS(SELECT 1 FROM runs WHERE session_id=?)`, w.BaseSHA, w.Branch, w.Path, id, id)
	return workClaimed(res, err)
}
