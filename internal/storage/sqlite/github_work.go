package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

const workQuery = `SELECT w.id,w.repo,w.issue,COALESCE(w.session_id,''),w.run_id,COALESCE(r.status,''),w.pr,w.publishing<>0
    FROM github_work w LEFT JOIN runs r ON r.id=w.run_id `

func scanWork(row interface{ Scan(...any) error }) (w storage.GitHubWork, err error) {
	err = row.Scan(&w.ID, &w.Repo, &w.Issue, &w.SessionID, &w.RunID, &w.RunStatus, &w.PR, &w.Publishing)
	return
}
func (db *DB) GetGitHubWork(ctx context.Context, scope, id string) (storage.GitHubWork, error) {
	w, err := scanWork(db.sql.QueryRowContext(ctx, workQuery+" WHERE w.workspace=? AND w.id=?", scope, id))
	return w, mapErr(err, id, db.path)
}
func (db *DB) ListGitHubWork(ctx context.Context, scope string) ([]storage.GitHubWork, error) {
	rows, err := db.sql.QueryContext(ctx, workQuery+" WHERE w.workspace=? ORDER BY w.rowid DESC", scope)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []storage.GitHubWork{}
	for rows.Next() {
		w, err := scanWork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (db *DB) ImportGitHubWork(ctx context.Context, scope, repo string, issue int) (storage.GitHubWork, error) {
	var id string
	err := db.sql.QueryRowContext(ctx, `INSERT INTO github_work(id,workspace,repo,issue) VALUES(?,?,?,?)
       ON CONFLICT(workspace,repo,issue) DO UPDATE SET repo=excluded.repo RETURNING id`, domain.NewID("work_"), scope, repo, issue).Scan(&id)
	if err != nil {
		return storage.GitHubWork{}, err
	}
	return db.GetGitHubWork(ctx, scope, id)
}

func workClaimed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return domain.E(domain.CodeConflict, "任务状态已变化，请刷新后重试")
	}
	return err
}

func (db *DB) ClaimGitHubWork(ctx context.Context, scope, id string, now time.Time) (w storage.GitHubWork, err error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return w, err
	}
	defer func() { _ = tx.Rollback() }()
	runID := domain.NewID("run_")
	var session string
	err = tx.QueryRowContext(ctx, `UPDATE github_work SET run_id=? WHERE workspace=? AND id=? AND run_id='' RETURNING COALESCE(session_id,'')`, runID, scope, id).Scan(&session)
	if err == sql.ErrNoRows {
		return w, domain.E(domain.CodeConflict, "此工作请求已启动或不存在")
	}
	if err != nil {
		return w, err
	}
	if session == "" {
		session, err = taskSession(ctx, tx, now)
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE github_work SET session_id=? WHERE id=?", session, id)
		}
	}
	if err != nil {
		return w, err
	}
	w, err = scanWork(tx.QueryRowContext(ctx, workQuery+" WHERE w.id=?", id))
	if err != nil {
		return w, err
	}
	return w, tx.Commit()
}

// Only undo a start known to have failed before any run was persisted.
func (db *DB) ReleaseGitHubWork(ctx context.Context, scope, id, runID string) error {
	_, err := db.sql.ExecContext(ctx, `UPDATE github_work SET run_id='' WHERE workspace=? AND id=? AND run_id=?
      AND NOT EXISTS(SELECT 1 FROM runs WHERE id=?)`, scope, id, runID, runID)
	return err
}

func (db *DB) ClaimPublication(ctx context.Context, scope, id string) error {
	return workClaimed(db.sql.ExecContext(ctx, `UPDATE github_work SET publishing=? WHERE workspace=? AND id=? AND publishing=0 AND pr=0
      AND EXISTS (SELECT 1 FROM runs WHERE id=github_work.run_id)`, db.now().UnixMilli(), scope, id))
}

func (db *DB) SetWorkPR(ctx context.Context, scope, id string, pr int) error {
	return workClaimed(db.sql.ExecContext(ctx, `UPDATE github_work SET pr=?,publishing=0 WHERE workspace=? AND id=? AND pr=0 AND publishing<>0`, pr, scope, id))
}

// A manual association may repair an ambiguous response, but cannot race
// the in-flight publish (HTTP timeout 12s). Checking the previous PR also
// prevents a stale tab from silently replacing a newer association.
func (db *DB) LinkWorkPR(ctx context.Context, scope, id string, pr, previous int) error {
	return workClaimed(db.sql.ExecContext(ctx, `UPDATE github_work SET pr=?, publishing=0 WHERE workspace=? AND id=? AND pr=?
      AND (publishing=0 OR publishing<?)`, pr, scope, id, previous, db.now().Add(-time.Minute).UnixMilli()))
}
