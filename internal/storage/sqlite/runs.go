package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func (db *DB) CreateSession(ctx context.Context, s storage.Session) error {
	if s.Worktree != nil {
		return db.createIsolatedSession(ctx, s)
	}
	_, err := db.sql.ExecContext(ctx, `INSERT INTO sessions(id, created_at, updated_at) VALUES(?, ?, ?)`, s.ID, formatTime(s.CreatedAt), formatTime(s.UpdatedAt))
	if err == nil && s.WorkspacePath != "" {
		_, err = db.sql.ExecContext(ctx, `UPDATE sessions SET workspace_path=? WHERE id=?`, s.WorkspacePath, s.ID)
	}
	return err
}

func (db *DB) ListSessions(ctx context.Context) ([]storage.SessionSummary, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT s.id, s.created_at, s.updated_at, s.archived_at, s.workspace_path, COALESCE(w.path, ''), COUNT(r.id), latest.status, latest.created_at,
		       COALESCE((SELECT substr(m.content, 1, 80) FROM messages m
		                 WHERE m.session_id = s.id AND m.kind = 'input'
		                   AND NOT EXISTS (SELECT 1 FROM goal_runs gr
		                                   WHERE gr.run_id = m.run_id AND gr.trigger IN ('start', 'continue', 'wrap_up'))
		                 ORDER BY m.created_at, m.id LIMIT 1),
		                (SELECT substr(g.objective, 1, 80) FROM session_goals g
		                 WHERE g.session_id = s.id
		                 ORDER BY g.created_at, g.id LIMIT 1), '')
		FROM sessions s
		LEFT JOIN session_worktrees w ON w.session_id = s.id
		LEFT JOIN runs r ON r.session_id = s.id
		LEFT JOIN runs latest ON latest.id = (
			SELECT r2.id FROM runs r2
			WHERE r2.session_id = s.id
			ORDER BY r2.created_at DESC, r2.id DESC
			LIMIT 1
		)
		GROUP BY s.id, s.created_at, s.updated_at, s.archived_at, s.workspace_path, w.path, latest.status, latest.created_at
		ORDER BY s.updated_at DESC, s.id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]storage.SessionSummary, 0)
	for rows.Next() {
		var session storage.SessionSummary
		var created, updated string
		var archivedAt, latestStatus, latestAt, workspacePath sql.NullString
		if err := rows.Scan(&session.ID, &created, &updated, &archivedAt, &workspacePath, &session.WorktreePath, &session.RunCount, &latestStatus, &latestAt, &session.Title); err != nil {
			return nil, err
		}
		if workspacePath.Valid {
			session.WorkspacePath = workspacePath.String
		}
		session.CreatedAt, err = parseTime(created)
		if err != nil {
			return nil, err
		}
		session.UpdatedAt, err = parseTime(updated)
		if err != nil {
			return nil, err
		}
		if archivedAt.Valid && archivedAt.String != "" {
			t, err := parseTime(archivedAt.String)
			if err != nil {
				return nil, err
			}
			session.ArchivedAt = &t
		}
		if latestStatus.Valid {
			session.LatestRunStatus = domain.RunStatus(latestStatus.String)
		}
		if latestAt.Valid {
			t, err := parseTime(latestAt.String)
			if err != nil {
				return nil, err
			}
			session.LatestRunAt = &t
		}
		out = append(out, session)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (db *DB) SetSessionArchived(ctx context.Context, id string, archived bool) (storage.Session, error) {
	var res sql.Result
	var err error
	if archived {
		res, err = db.sql.ExecContext(ctx, `UPDATE sessions SET archived_at = COALESCE(archived_at, ?) WHERE id = ?`, formatTime(db.now()), id)
	} else {
		res, err = db.sql.ExecContext(ctx, `UPDATE sessions SET archived_at = NULL WHERE id = ?`, id)
	}
	if err != nil {
		return storage.Session{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return storage.Session{}, err
	} else if n == 0 {
		return storage.Session{}, domain.E(domain.CodeNotFound, "session not found").WithRef(id)
	}
	return db.GetSession(ctx, id)
}

func (db *DB) DeleteSession(ctx context.Context, id string) (err error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var exists int
	if err = tx.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE id = ?`, id).Scan(&exists); err != nil {
		return mapErr(err, id, db.path)
	}

	var activeRuns int
	if err = tx.QueryRowContext(ctx, `
		SELECT COUNT(1) FROM runs
		WHERE session_id = ? AND status NOT IN (?, ?, ?)`,
		id, domain.RunCompleted, domain.RunFailed, domain.RunCancelled).Scan(&activeRuns); err != nil {
		return err
	}
	if activeRuns > 0 {
		err = domain.E(domain.CodeConflict, "会话正在运行中，请先停止后再删除").WithRef(id)
		return err
	}

	if _, err = tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS _delete_session_runs (id TEXT PRIMARY KEY)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM _delete_session_runs`); err != nil {
		return err
	}
	defer func() {
		_, _ = tx.ExecContext(ctx, `DROP TABLE IF EXISTS _delete_session_runs`)
	}()

	if _, err = tx.ExecContext(ctx, `INSERT INTO _delete_session_runs(id) SELECT id FROM runs WHERE session_id = ?`, id); err != nil {
		return err
	}

	var imageTable int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name='tool_image_artifacts'`).Scan(&imageTable); err != nil {
		return err
	}
	if imageTable == 1 {
		if _, err = tx.ExecContext(ctx, `DELETE FROM tool_image_artifacts WHERE run_id IN (SELECT id FROM _delete_session_runs)`); err != nil {
			return err
		}
	}

	// Delete run-scoped snapshots (keep unassigned snapshots intact).
	if _, err = tx.ExecContext(ctx, `
		DELETE FROM workspace_snapshots
		WHERE CASE
			WHEN run_id <> '' THEN run_id
			WHEN label LIKE 'rewind-safety/%' THEN substr(substr(label, length('rewind-safety/') + 1), 1, instr(substr(label, length('rewind-safety/') + 1), '/') - 1)
			WHEN label LIKE 'run_%/%' THEN substr(label, 1, instr(label, '/') - 1)
			ELSE ''
		END IN (SELECT id FROM _delete_session_runs)`); err != nil {
		return err
	}

	// Delete child rows referencing model_responses, tool_batches, runs, turns, and sessions.
	runQueries := []string{
		`DELETE FROM provider_continuations WHERE response_id IN (SELECT id FROM model_responses WHERE run_id IN (SELECT id FROM _delete_session_runs))`,
		`DELETE FROM model_response_items WHERE response_id IN (SELECT id FROM model_responses WHERE run_id IN (SELECT id FROM _delete_session_runs))`,
		`DELETE FROM model_responses WHERE run_id IN (SELECT id FROM _delete_session_runs)`,
		`DELETE FROM tool_invocations WHERE run_id IN (SELECT id FROM _delete_session_runs)`,
		`DELETE FROM tool_batches WHERE run_id IN (SELECT id FROM _delete_session_runs)`,
		`DELETE FROM steps WHERE run_id IN (SELECT id FROM _delete_session_runs)`,
		`DELETE FROM events WHERE run_id IN (SELECT id FROM _delete_session_runs)`,
		`DELETE FROM checkpoints WHERE run_id IN (SELECT id FROM _delete_session_runs)`,
		`DELETE FROM run_leases WHERE run_id IN (SELECT id FROM _delete_session_runs)`,
		`DELETE FROM approvals WHERE run_id IN (SELECT id FROM _delete_session_runs)`,
		`DELETE FROM idempotency_keys WHERE run_id IN (SELECT id FROM _delete_session_runs)`,
		`DELETE FROM run_images WHERE run_id IN (SELECT id FROM _delete_session_runs)`,
	}
	for _, query := range runQueries {
		if _, err = tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}

	sessionQueries := []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM scoped_grants WHERE session_id = ? OR run_id IN (SELECT id FROM _delete_session_runs)`, []any{id}},
		{`DELETE FROM summary_jobs WHERE session_id = ? OR run_id IN (SELECT id FROM _delete_session_runs)`, []any{id}},
		{`DELETE FROM follow_ups WHERE session_id = ? OR run_id IN (SELECT id FROM _delete_session_runs)`, []any{id}},
		{`DELETE FROM messages WHERE session_id = ?`, []any{id}},
		{`DELETE FROM message_sync WHERE session_id = ?`, []any{id}},
		{`DELETE FROM turn_summaries WHERE turn_id IN (SELECT id FROM turns WHERE session_id = ?)`, []any{id}},
		{`DELETE FROM session_memories WHERE session_id = ?`, []any{id}},
		{`DELETE FROM history_exact WHERE source_id IN (SELECT source_id FROM history_docs WHERE session_id = ?)`, []any{id}},
		{`DELETE FROM history_fts WHERE session_id = ?`, []any{id}},
		{`DELETE FROM history_docs WHERE session_id = ?`, []any{id}},
		{`DELETE FROM runs WHERE session_id = ?`, []any{id}},
		{`DELETE FROM turns WHERE session_id = ?`, []any{id}},
		{`DELETE FROM sessions WHERE id = ?`, []any{id}},
	}
	for _, q := range sessionQueries {
		if _, err = tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}

	if _, err = tx.ExecContext(ctx, `DROP TABLE IF EXISTS _delete_session_runs`); err != nil {
		return err
	}

	fkRows, fkErr := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if fkErr != nil {
		err = fkErr
		return err
	}
	var violations []string
	for fkRows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int
		if err = fkRows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			_ = fkRows.Close()
			return err
		}
		violations = append(violations, fmt.Sprintf("table=%s rowid=%v parent=%s fkid=%d", table, rowid, parent, fkid))
	}
	if err = fkRows.Err(); err != nil {
		_ = fkRows.Close()
		return err
	}
	_ = fkRows.Close()
	if len(violations) > 0 {
		err = fmt.Errorf("foreign key check failed: %s", strings.Join(violations, "; "))
		return err
	}

	if err = tx.Commit(); err != nil {
		return err
	}

	db.cleanupImages(context.WithoutCancel(ctx))
	return nil
}

// CompactionTurnInput is the canonical fallback for turns recorded in the
// conversation but never copied to history (e.g. cancelled during setup).
func (db *DB) CompactionTurnInput(ctx context.Context, sessionID, turnID string) (string, error) {
	var input string
	err := db.sql.QueryRowContext(ctx, "SELECT user_input FROM turns WHERE session_id=? AND id=?", sessionID, turnID).Scan(&input)
	return redactHistoryText(input), mapErr(err, turnID, db.path)
}

func (db *DB) CreateTurn(ctx context.Context, t storage.Turn) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertTurn(ctx, tx, t); err != nil {
		return err
	}
	return tx.Commit()
}

func insertTurn(ctx context.Context, tx *sql.Tx, t storage.Turn) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO turns(id, session_id, user_input, status, created_at) VALUES(?, ?, ?, ?, ?)`,
		t.ID, t.SessionID, t.UserInput, t.Status, formatTime(t.CreatedAt)); err != nil {
		return err
	}
	return insertMessage(ctx, tx, storage.Message{
		ID: "msg_user_" + t.ID, SessionID: t.SessionID, TurnID: t.ID,
		Role: "user", Source: "turn", Kind: "input", Status: "recorded", Content: t.UserInput, CreatedAt: t.CreatedAt,
	})
}

func (db *DB) CreateRun(ctx context.Context, r storage.Run) error {
	return db.CreateRunWithPreferences(ctx, r, nil)
}

func (db *DB) CreateRunWithPreferences(ctx context.Context, r storage.Run, change *storage.SessionPreferencesUpdate) error {
	return db.CreateRunWithImages(ctx, r, change, nil)
}

func (db *DB) RunImage(ctx context.Context, runID, hash string) ([]byte, error) {
	var data []byte
	err := db.sql.QueryRowContext(ctx, "SELECT data FROM run_images WHERE run_id=? AND sha256=?", runID, hash).Scan(&data)
	return data, mapErr(err, runID, db.path)
}

func (db *DB) CreateRunWithImages(ctx context.Context, r storage.Run, change *storage.SessionPreferencesUpdate, images map[string][]byte) error {
	return db.createRunWithTurn(ctx, nil, r, change, images, nil)
}

// CreateTurnAndRunWithImages publishes the user input and run together.
func (db *DB) CreateTurnAndRunWithImages(ctx context.Context, turn storage.Turn, run storage.Run, change *storage.SessionPreferencesUpdate, images map[string][]byte, created storage.Event) error {
	return db.createRunWithTurn(ctx, &turn, run, change, images, &created)
}

func (db *DB) createRunWithTurn(ctx context.Context, turn *storage.Turn, r storage.Run, change *storage.SessionPreferencesUpdate, images map[string][]byte, event *storage.Event) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if turn != nil {
		if err := insertTurn(ctx, tx, *turn); err != nil {
			return err
		}
	}
	if err := insertRun(ctx, tx, r); err != nil {
		return err
	}
	for hash, data := range images {
		if _, err := tx.ExecContext(ctx, "INSERT INTO run_images(run_id,sha256,data) VALUES(?,?,?)", r.ID, hash, data); err != nil {
			return err
		}
	}
	if change != nil {
		current, err := readSessionPreferences(ctx, tx, r.SessionID)
		if err != nil {
			return err
		}
		if current == change.Previous {
			if err := db.saveSessionPreferences(ctx, tx, change.Next); err != nil {
				return err
			}
		}
	}
	var seq int64
	if event != nil {
		seq, err = insertEvent(ctx, tx, *event)
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if event != nil {
		db.eventCommitted(r.ID, seq)
	}
	return nil
}

func insertRun(ctx context.Context, tx *sql.Tx, r storage.Run) error {
	budget, err := json.Marshal(r.Budget)
	if err != nil {
		return err
	}
	errJSON, err := marshalError(r.Error)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `
		INSERT INTO runs(id, parent_run_id, parent_invocation_id, session_id, turn_id, workspace_id, project_id, status, wait_reason, budget_json, version, final_answer, error_json, created_at, updated_at, worktree_base_sha, worktree_branch, worktree_path, plan_mode, plan_source_run_id, worktree_state)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.ParentRunID, r.ParentInvocationID, r.SessionID, r.TurnID, r.WorkspaceID, r.ProjectID, r.Status, r.WaitReason, string(budget), r.Version, r.FinalAnswer, errJSON, formatTime(r.CreatedAt), formatTime(r.UpdatedAt), r.WorktreeBaseSHA, r.WorktreeBranch, r.WorktreePath, r.PlanMode, r.PlanSourceRunID, r.WorktreeState); err != nil {
		return err
	}
	if r.WorkspacePath != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET workspace_path=? WHERE id=?`, r.WorkspacePath, r.ID); err != nil {
			return err
		}
	}
	if r.ParentRunID == "" && r.TurnID != "" {
		if _, err := tx.ExecContext(ctx, "UPDATE messages SET run_id = COALESCE((SELECT root.id FROM runs root WHERE root.turn_id = ? AND root.session_id = ? AND root.parent_run_id = '' ORDER BY root.created_at, root.id LIMIT 1), '') WHERE id = ? AND session_id = ? AND turn_id = ?", r.TurnID, r.SessionID, "msg_user_"+r.TurnID, r.SessionID, r.TurnID); err != nil {
			return err
		}
	}
	if lease, ok := storage.InitialRunLease(ctx, r.ID); ok {
		if _, err := tx.ExecContext(ctx, `INSERT INTO run_leases(run_id,owner_id,lease_version,expires_at,heartbeat_at)
			VALUES(?,?,?,?,?)`, r.ID, lease.OwnerID, lease.LeaseVersion, formatTime(lease.ExpiresAt), formatTime(lease.HeartbeatAt)); err != nil {
			return err
		}
	}
	_, err = linkGoalUserRunTx(ctx, tx, r, r.CreatedAt)
	return err
}

func (db *DB) GetRun(ctx context.Context, id string) (storage.Run, error) {
	row := db.sql.QueryRowContext(ctx, `
		SELECT id, parent_run_id, parent_invocation_id, session_id, turn_id, workspace_id, workspace_path, project_id, status, wait_reason, budget_json, version, final_answer, error_json, created_at, updated_at, worktree_base_sha, worktree_branch, worktree_path, plan_mode, plan_source_run_id, worktree_state
		FROM runs WHERE id = ?`, id)
	return scanRun(row, id, db.path)
}

func (db *DB) ListRuns(ctx context.Context, sessionID string) ([]storage.Run, error) {
	q := `SELECT id, parent_run_id, parent_invocation_id, session_id, turn_id, workspace_id, workspace_path, project_id, status, wait_reason, budget_json, version, final_answer, error_json, created_at, updated_at, worktree_base_sha, worktree_branch, worktree_path, plan_mode, plan_source_run_id, worktree_state FROM runs`
	var (
		rows *sql.Rows
		err  error
	)
	if sessionID == "" {
		rows, err = db.sql.QueryContext(ctx, q+` ORDER BY created_at ASC LIMIT 200`)
	} else {
		rows, err = db.sql.QueryContext(ctx, q+` WHERE session_id = ? ORDER BY created_at ASC, id ASC`, sessionID)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []storage.Run
	for rows.Next() {
		r, err := scanRun(rows, "")
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListRunsByStatus reads all matching runs across sessions without the interactive
// ListRuns limit. It does not change run state or acquire leases.
func (db *DB) ListRunsByStatus(ctx context.Context, status domain.RunStatus) ([]storage.Run, error) {
	return db.statusRuns(ctx, status, nil, false)
}

func (db *DB) ListExpiredRunningRuns(ctx context.Context, now time.Time) ([]storage.Run, error) {
	return db.statusRuns(ctx, domain.RunRunning, &now, false)
}

// ListRecoveryCandidates isolates malformed rows during automatic startup.
// Interactive reads and explicit recovery still report decoding errors.
func (db *DB) ListRecoveryCandidates(ctx context.Context, status domain.RunStatus, now time.Time) ([]storage.Run, error) {
	if status == domain.RunRunning {
		return db.statusRuns(ctx, status, &now, true)
	}
	return db.statusRuns(ctx, status, nil, true)
}

func (db *DB) statusRuns(ctx context.Context, status domain.RunStatus, expiredAt *time.Time, skipMalformed bool) ([]storage.Run, error) {
	query := `SELECT r.id, r.parent_run_id, r.parent_invocation_id, r.session_id, r.turn_id, r.workspace_id, r.workspace_path, r.project_id, r.status, r.wait_reason, r.budget_json, r.version, r.final_answer, r.error_json, r.created_at, r.updated_at, r.worktree_base_sha, r.worktree_branch, r.worktree_path, r.plan_mode, r.plan_source_run_id, r.worktree_state
        FROM runs r WHERE r.status = ?`
	args := []any{status}
	if expiredAt != nil {
		query += ` AND NOT EXISTS (SELECT 1 FROM run_leases l WHERE l.run_id=r.id AND l.expires_at>?)`
		args = append(args, formatTime(*expiredAt))
	}
	rows, err := db.sql.QueryContext(ctx, query+" ORDER BY r.created_at ASC, r.id ASC", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]storage.Run, 0)
	for rows.Next() {
		r, err := scanRun(rows, "")
		if err != nil {
			if skipMalformed && ctx.Err() == nil {
				log.Printf("deferring recovery of malformed %s run %q (%T)", status, r.ID, err)
				continue
			}
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (db *DB) CompareAndSwapRun(ctx context.Context, next storage.Run, expectedVersion int64) error {
	budget, err := json.Marshal(next.Budget)
	if err != nil {
		return err
	}
	errJSON, err := marshalError(next.Error)
	if err != nil {
		return err
	}
	res, err := db.sql.ExecContext(ctx, `
		UPDATE runs
		SET status = ?, wait_reason = ?, budget_json = ?, final_answer = ?, error_json = ?, version = ?, updated_at = ?
		WHERE id = ? AND version = ?`,
		next.Status, next.WaitReason, string(budget), next.FinalAnswer, errJSON, expectedVersion+1, formatTime(next.UpdatedAt), next.ID, expectedVersion)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.E(domain.CodeConflict, "run version conflict").WithRef(next.ID)
	}
	return nil
}

// CreateChild publishes the reservation, turn, child and both audit events
// together. Notify subscribers only after both streams are durable.
func (db *DB) CreateChild(ctx context.Context, turn storage.Turn, child storage.Run, created, started storage.Event) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := checkExecutionLease(ctx, tx, child.ParentRunID); err != nil {
		return err
	}
	var ancestor string
	if err := tx.QueryRowContext(ctx, "SELECT parent_run_id FROM runs WHERE id = ?", child.ParentRunID).Scan(&ancestor); err != nil {
		return mapErr(err, child.ParentRunID, db.path)
	}
	for _, id := range []string{ancestor, child.ParentRunID} {
		if id == "" {
			continue
		}
		budget, err := loadBudget(ctx, tx, id, db.path)
		if err != nil {
			return err
		}
		next, err := budget.Charge(domain.ChargeChild, 1)
		if err != nil {
			return err
		}
		if err := saveBudget(ctx, tx, id, next, formatTime(db.now())); err != nil {
			return err
		}
	}
	if err := insertTurn(ctx, tx, turn); err != nil {
		return err
	}
	if err := insertRun(ctx, tx, child); err != nil {
		return err
	}
	childSeq, err := insertEvent(ctx, tx, created)
	if err != nil {
		return err
	}
	parentSeq, err := insertEvent(ctx, tx, started)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	db.eventCommitted(child.ID, childSeq)
	db.eventCommitted(child.ParentRunID, parentSeq)
	return nil
}

func (db *DB) Charge(ctx context.Context, runID string, kind domain.ChargeKind, n int) error {
	var parentID string
	err := db.sql.QueryRowContext(ctx, `SELECT parent_run_id FROM runs WHERE id = ?`, runID).Scan(&parentID)
	if err != nil {
		return mapErr(err, runID, db.path)
	}
	if parentID != "" {
		return db.ChargePair(ctx, parentID, runID, kind, n)
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := checkExecutionLease(ctx, tx, runID); err != nil {
		return err
	}
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT budget_json FROM runs WHERE id = ?`, runID).Scan(&raw); err != nil {
		return mapErr(err, runID, db.path)
	}
	var b domain.Budget
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return err
	}
	next, err := b.Charge(kind, n)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET budget_json = ?, updated_at = ? WHERE id = ?`, string(encoded), formatTime(db.now()), runID); err != nil {
		return err
	}
	return tx.Commit()
}

// ChargePair applies one nested charge to the parent and the child in a single
// transaction. If either budget would be exceeded, neither row changes.
func (db *DB) ChargePair(ctx context.Context, parentID, childID string, kind domain.ChargeKind, n int) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := checkExecutionLease(ctx, tx, childID); err != nil {
		return err
	}
	load := func(id string) (domain.Budget, error) {
		var raw string
		if err := tx.QueryRowContext(ctx, `SELECT budget_json FROM runs WHERE id = ?`, id).Scan(&raw); err != nil {
			return domain.Budget{}, mapErr(err, id, db.path)
		}
		var b domain.Budget
		if err := json.Unmarshal([]byte(raw), &b); err != nil {
			return domain.Budget{}, err
		}
		return b, nil
	}
	parent, err := load(parentID)
	if err != nil {
		return err
	}
	child, err := load(childID)
	if err != nil {
		return err
	}
	nextParent, nextChild, err := domain.ChargeNested(parent, child, kind, n)
	if err != nil {
		return err
	}
	when := formatTime(db.now())
	write := func(id string, b domain.Budget) error {
		raw, err := json.Marshal(b)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE runs SET budget_json = ?, updated_at = ? WHERE id = ?`, string(raw), when, id)
		return err
	}
	if err := write(parentID, nextParent); err != nil {
		return err
	}
	if err := write(childID, nextChild); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) AcquireLease(ctx context.Context, runID, owner string, now, expires time.Time) (storage.Lease, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.Lease{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var cur storage.Lease
	var exp, beat string
	err = tx.QueryRowContext(ctx, `SELECT owner_id, lease_version, expires_at, heartbeat_at FROM run_leases WHERE run_id = ?`, runID).
		Scan(&cur.OwnerID, &cur.LeaseVersion, &exp, &beat)
	version := int64(1)
	if err == nil {
		cur.ExpiresAt, _ = parseTime(exp)
		if cur.ExpiresAt.After(now) {
			return storage.Lease{}, domain.E(domain.CodeLease, "run lease is held").WithRef(runID)
		}
		version = cur.LeaseVersion + 1
		if _, err := tx.ExecContext(ctx, `UPDATE run_leases SET owner_id = ?, lease_version = ?, expires_at = ?, heartbeat_at = ? WHERE run_id = ?`,
			owner, version, formatTime(expires), formatTime(now), runID); err != nil {
			return storage.Lease{}, err
		}
	} else if err == sql.ErrNoRows {
		if _, err := tx.ExecContext(ctx, `INSERT INTO run_leases(run_id, owner_id, lease_version, expires_at, heartbeat_at) VALUES(?, ?, ?, ?, ?)`,
			runID, owner, version, formatTime(expires), formatTime(now)); err != nil {
			return storage.Lease{}, err
		}
	} else {
		return storage.Lease{}, err
	}
	if err := tx.Commit(); err != nil {
		return storage.Lease{}, err
	}
	return storage.Lease{RunID: runID, OwnerID: owner, LeaseVersion: version, ExpiresAt: expires, HeartbeatAt: now}, nil
}

func (db *DB) HeartbeatLease(ctx context.Context, runID, owner string, version int64, now, expires time.Time) error {
	res, err := db.sql.ExecContext(ctx, `
		UPDATE run_leases SET heartbeat_at = ?, expires_at = ?
		WHERE run_id = ? AND owner_id = ? AND lease_version = ? AND expires_at > ?`,
		formatTime(now), formatTime(expires), runID, owner, version, formatTime(now))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.E(domain.CodeLease, "lease heartbeat rejected").WithRef(runID)
	}
	return nil
}

func (db *DB) RequireLease(ctx context.Context, runID, owner string, version int64, now time.Time) error {
	var n int
	err := db.sql.QueryRowContext(ctx, `
		SELECT COUNT(1) FROM run_leases
		WHERE run_id = ? AND owner_id = ? AND lease_version = ? AND expires_at > ?`,
		runID, owner, version, formatTime(now)).Scan(&n)
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.E(domain.CodeLease, "lease is not valid for this owner").WithRef(runID)
	}
	return nil
}

func checkExecutionLease(ctx context.Context, tx *sql.Tx, runID string) error {
	lease, now, ok := storage.ExecutionLease(ctx, runID)
	if !ok {
		return nil
	}
	var valid int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM run_leases
		WHERE run_id=? AND owner_id=? AND lease_version=? AND expires_at>?`,
		runID, lease.OwnerID, lease.LeaseVersion, formatTime(now)).Scan(&valid); err != nil {
		return err
	}
	if valid != 1 {
		return domain.E(domain.CodeLease, "execution lost its lease").WithRef(runID)
	}
	return nil
}

func (db *DB) CommitRunTransition(ctx context.Context, next storage.Run, expectedVersion int64, ev storage.Event) error {
	return db.commitRunTransition(ctx, next, expectedVersion, ev, nil)
}

func (db *DB) CommitCheckpointAndTransition(ctx context.Context, next storage.Run, expectedVersion int64, ev storage.Event, checkpoint []byte) error {
	if len(checkpoint) == 0 {
		return domain.E(domain.CodeInvalidArgument, "checkpoint snapshot is required")
	}
	return db.commitRunTransition(ctx, next, expectedVersion, ev, checkpoint)
}

func (db *DB) commitRunTransition(ctx context.Context, next storage.Run, expectedVersion int64, ev storage.Event, checkpoint []byte) error {
	if !ev.Persistent {
		return domain.E(domain.CodeInvalidArgument, "run transition requires a persistent event")
	}
	errJSON, err := marshalError(next.Error)
	if err != nil {
		return err
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := checkExecutionLease(ctx, tx, next.ID); err != nil {
		return err
	}
	var reply any
	if next.Status == domain.RunCompleted {
		// Counters may have advanced since the agent read the run. Capture
		// the accepted answer's usage from the same transaction as its status.
		b, err := loadBudget(ctx, tx, next.ID, db.path)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(domain.ReplyUsage{Captured: true, Input: b.UsedInputTokens, Output: b.UsedOutputTokens,
			Cached: b.UsedCachedInputTokens, Reasoning: b.UsedReasoningTokens, LatencyMS: b.UsedModelLatencyMS,
			CacheReported: b.CacheReported})
		if err != nil {
			return err
		}
		reply = string(encoded)
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE runs
		SET status = ?, wait_reason = ?, budget_json = CASE WHEN ? IS NULL THEN budget_json ELSE json_set(budget_json, '$.reply_usage', json(?)) END,
			final_answer = ?, error_json = ?, version = ?, updated_at = ?
		WHERE id = ? AND version = ?`,
		next.Status, next.WaitReason, reply, reply, next.FinalAnswer, errJSON, expectedVersion+1, formatTime(next.UpdatedAt), next.ID, expectedVersion)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.E(domain.CodeConflict, "run version conflict").WithRef(next.ID)
	}
	ev.RunID = next.ID
	ev.Persistent = true
	seq, err := insertEvent(ctx, tx, ev)
	if err != nil {
		return err
	}
	if len(checkpoint) > 0 {
		ckpTime := next.UpdatedAt
		if ckpTime.IsZero() {
			ckpTime = db.now()
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO checkpoints(id, run_id, version, snapshot_json, event_seq, created_at)
			VALUES(?, ?, ?, ?, ?, ?)`,
			domain.NewID("ckp_"), next.ID, expectedVersion+1, string(checkpoint), seq, formatTime(ckpTime)); err != nil {
			return err
		}
	}
	if err := insertTransitionMessages(ctx, tx, next, ev); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	db.eventCommitted(next.ID, seq)
	return nil
}

func insertTransitionMessages(ctx context.Context, tx *sql.Tx, run storage.Run, ev storage.Event) error {
	created := ev.CreatedAt
	if created.IsZero() {
		created = time.Now().UTC()
	}
	switch run.Status {
	case domain.RunCompleted:
		if strings.TrimSpace(run.FinalAnswer) != "" {
			var answerResponseID string
			if err := tx.QueryRowContext(ctx, `SELECT final_answer_response_id FROM runs WHERE id = ?`, run.ID).Scan(&answerResponseID); err != nil {
				return err
			}
			if answerResponseID == "" {
				if err := insertMessage(ctx, tx, storage.Message{
					ID: "msg_answer_" + run.ID, SessionID: run.SessionID, RunID: run.ID, TurnID: run.TurnID,
					Role: "assistant", Source: "run", Kind: "response", Status: "recorded", Content: run.FinalAnswer, CreatedAt: created,
				}); err != nil {
					return err
				}
			}
		}
		return insertTerminalStatusMessage(ctx, tx, run, ev, created)
	case domain.RunFailed, domain.RunCancelled:
		// A Stop-vetoed final candidate remains in the run trace, but isn't
		// a published chat answer. Other responses and other failure/cancel
		// paths preserve the chat's recorded history.
		if responseID, ok := storage.ProvisionalAnswer(ctx, run.ID); ok &&
			run.Status == domain.RunFailed && run.Error != nil && run.Error.Code == "hook_blocked" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM messages WHERE run_id=? AND id=?", run.ID, "msg_response_"+responseID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE runs SET final_answer_response_id='' WHERE id=? AND final_answer_response_id=?", run.ID, responseID); err != nil {
				return err
			}
		}
		return insertTerminalStatusMessage(ctx, tx, run, ev, created)
	default:
		return nil
	}
}

func insertTerminalStatusMessage(ctx context.Context, tx *sql.Tx, run storage.Run, ev storage.Event, created time.Time) error {
	status := "recorded"
	content := string(run.Status)
	if run.Status == domain.RunFailed {
		status = "failed"
	} else if run.Status == domain.RunCancelled {
		status = "cancelled"
	}
	if run.Error != nil && run.Error.Message != "" {
		content = run.Error.Message
	}
	return insertMessage(ctx, tx, storage.Message{
		ID: "msg_status_" + run.ID, SessionID: run.SessionID, RunID: run.ID, TurnID: run.TurnID,
		Role: "system", Source: "run", Kind: "run_status", Status: status, Content: content, CreatedAt: created, Event: ev.Type,
	})
}

func (db *DB) SaveCheckpoint(ctx context.Context, runID string, version int64, snapshot []byte, now time.Time) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := checkExecutionLease(ctx, tx, runID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO checkpoints(id, run_id, version, snapshot_json, event_seq, created_at)
		VALUES(?, ?, ?, ?, (SELECT COALESCE(MAX(seq), 0) FROM events WHERE run_id = ?), ?)`,
		domain.NewID("ckp_"), runID, version, string(snapshot), runID, formatTime(now))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) LatestCheckpoint(ctx context.Context, runID string) ([]byte, error) {
	var raw string
	err := db.sql.QueryRowContext(ctx, `
		SELECT snapshot_json FROM checkpoints WHERE run_id = ?
		ORDER BY version DESC, created_at DESC, rowid DESC LIMIT 1`, runID).Scan(&raw)
	if err != nil {
		return nil, mapErr(err, runID, db.path)
	}
	return []byte(raw), nil
}

// LatestCheckpointAtOrBefore locates a whole checkpoint by its actual event
// boundary. Legacy checkpoints without a sequence are never guessed from time
// or run version.
func (db *DB) LatestCheckpointAtOrBefore(ctx context.Context, runID string, eventSeq int64) ([]byte, int64, error) {
	var raw string
	var seq sql.NullInt64
	err := db.sql.QueryRowContext(ctx, `
		SELECT snapshot_json, event_seq FROM checkpoints
		WHERE run_id = ? AND event_seq IS NOT NULL AND event_seq <= ?
		ORDER BY event_seq DESC, version DESC, created_at DESC LIMIT 1`, runID, eventSeq).Scan(&raw, &seq)
	if err != nil {
		return nil, 0, mapErr(err, runID, db.path)
	}
	if !seq.Valid {
		return nil, 0, fmt.Errorf("checkpoint for run %q has no event sequence", runID)
	}
	return []byte(raw), seq.Int64, nil
}

// RewindChat removes events after the requested boundary and drops newer
// checkpoints in one transaction. It refuses to mutate anything when the run
// has no checkpoint at or before that boundary.
func (db *DB) RewindChat(ctx context.Context, runID string, eventSeq int64) (storage.ChatRewindResult, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.ChatRewindResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var checkpointSeq, checkpointVersion int64
	var checkpointTime string
	if err := tx.QueryRowContext(ctx, `
		SELECT event_seq, version, created_at FROM checkpoints
		WHERE run_id = ? AND event_seq IS NOT NULL AND event_seq <= ?
		ORDER BY event_seq DESC, version DESC, created_at DESC LIMIT 1`, runID, eventSeq).Scan(&checkpointSeq, &checkpointVersion, &checkpointTime); err != nil {
		if err == sql.ErrNoRows {
			return storage.ChatRewindResult{}, fmt.Errorf("run %q has no checkpoint at or before event seq %d", runID, eventSeq)
		}
		return storage.ChatRewindResult{}, err
	}
	var result storage.ChatRewindResult
	result.CheckpointSeq = checkpointSeq
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(1), COALESCE(MIN(seq), 0), COALESCE(MAX(seq), 0)
		FROM events WHERE run_id = ? AND seq > ?`, runID, eventSeq).
		Scan(&result.DeletedEvents, &result.FirstSeq, &result.LastSeq); err != nil {
		return storage.ChatRewindResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE run_id = ? AND seq > ?`, runID, eventSeq); err != nil {
		return storage.ChatRewindResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM checkpoints WHERE run_id = ? AND
		(event_seq IS NULL OR event_seq > ? OR version > ? OR (version = ? AND created_at > ?))`,
		runID, checkpointSeq, checkpointVersion, checkpointVersion, checkpointTime); err != nil {
		return storage.ChatRewindResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return storage.ChatRewindResult{}, err
	}
	return result, nil
}

func (db *DB) LookupIdempotency(ctx context.Context, runID, toolName, key string) (json.RawMessage, bool, error) {
	var raw string
	err := db.sql.QueryRowContext(ctx, `
		SELECT result_json FROM idempotency_keys WHERE run_id = ? AND tool_name = ? AND idempotency_key = ?`,
		runID, toolName, key).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(raw), true, nil
}

func (db *DB) SaveIdempotency(ctx context.Context, runID, toolName, key string, result json.RawMessage, now time.Time) error {
	_, err := db.sql.ExecContext(ctx, `
		INSERT INTO idempotency_keys(idempotency_key, run_id, tool_name, result_json, created_at)
		VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(idempotency_key, run_id, tool_name) DO NOTHING`,
		key, runID, toolName, string(result), formatTime(now))
	return err
}

// ExtendBudget raises the limits of one run and returns the stored budget.
func (db *DB) ExtendBudget(ctx context.Context, runID string, x domain.BudgetExtension) (domain.Budget, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return domain.Budget{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := checkExecutionLease(ctx, tx, runID); err != nil {
		return domain.Budget{}, err
	}
	b, err := loadBudget(ctx, tx, runID, db.path)
	if err != nil {
		return domain.Budget{}, err
	}
	next, err := b.Extend(x)
	if err != nil {
		return domain.Budget{}, err
	}
	if err := saveBudget(ctx, tx, runID, next, formatTime(db.now())); err != nil {
		return domain.Budget{}, err
	}
	return next, tx.Commit()
}

// ChargeUsage records the tokens and cost of a finished model call on the run
// and, for a child run, on its parent in the same transaction.
func (db *DB) ChargeUsage(ctx context.Context, runID string, u domain.UsageCharge) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var parentID string
	if err := tx.QueryRowContext(ctx, `SELECT parent_run_id FROM runs WHERE id = ?`, runID).Scan(&parentID); err != nil {
		return mapErr(err, runID, db.path)
	}
	when := formatTime(db.now())
	for _, id := range []string{runID, parentID} {
		if id == "" {
			continue
		}
		b, err := loadBudget(ctx, tx, id, db.path)
		if err != nil {
			return err
		}
		if err := saveBudget(ctx, tx, id, b.AddUsage(u), when); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func loadBudget(ctx context.Context, tx *sql.Tx, runID string, path ...string) (domain.Budget, error) {
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT budget_json FROM runs WHERE id = ?`, runID).Scan(&raw); err != nil {
		return domain.Budget{}, mapErr(err, runID, path...)
	}
	var b domain.Budget
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return domain.Budget{}, err
	}
	return b, nil
}

func saveBudget(ctx context.Context, tx *sql.Tx, runID string, b domain.Budget, when string) error {
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "UPDATE runs SET budget_json = ?, updated_at = ? WHERE id = ?", string(raw), when, runID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return domain.E(domain.CodeNotFound, "run not found").WithRef(runID)
	}
	return err
}

// RunModelLatencyMS sums persisted per-response model latency for runs whose
// budget_json predates UsedModelLatencyMS tracking.
func (db *DB) RunModelLatencyMS(ctx context.Context, runID string) (int64, error) {
	var total int64
	err := db.sql.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(CAST(json_extract(usage_json, '$.latency_ms') AS INTEGER)), 0)
		FROM model_responses
		WHERE run_id = ?`, runID).Scan(&total)
	return total, err
}

// Keep the expired generation so re-acquiring with the same owner never reuses it.
func (db *DB) ReleaseLease(ctx context.Context, runID, owner string, version int64) error {
	_, err := db.sql.ExecContext(ctx, `UPDATE run_leases SET expires_at = '0001-01-01T00:00:00Z' WHERE run_id = ? AND owner_id = ? AND lease_version = ?`, runID, owner, version)
	return err
}

func (db *DB) AppendEvent(ctx context.Context, ev storage.Event) (int64, error) {
	if !ev.Persistent {
		return 0, domain.E(domain.CodeInvalidArgument, "ephemeral events are not stored")
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	seq, err := insertEvent(ctx, tx, ev)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	db.eventCommitted(ev.RunID, seq)
	return seq, nil
}

type eventWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func insertEvent(ctx context.Context, tx eventWriter, ev storage.Event) (int64, error) {
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM events WHERE run_id = ?`, ev.RunID).Scan(&seq); err != nil {
		return 0, err
	}
	if ev.ID == "" {
		ev.ID = domain.NewID("evt_")
	}
	if len(ev.Payload) == 0 {
		ev.Payload = json.RawMessage(`{}`)
	}
	if ev.Classification == "" {
		ev.Classification = "internal"
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO events(event_id, run_id, seq, batch_id, invocation_id, type, payload_json, classification, created_at, persistent)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`,
		ev.ID, ev.RunID, seq, ev.BatchID, ev.InvocationID, ev.Type, string(ev.Payload), string(ev.Classification), formatTime(ev.CreatedAt))
	if err != nil {
		return 0, err
	}
	return seq, nil
}

func (db *DB) ListEvents(ctx context.Context, runID string, afterSeq int64) ([]storage.Event, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT event_id, run_id, seq, batch_id, invocation_id, type, payload_json, classification, created_at
		FROM events WHERE run_id = ? AND seq > ? ORDER BY seq ASC`, runID, afterSeq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []storage.Event
	for rows.Next() {
		var ev storage.Event
		var payload, created string
		if err := rows.Scan(&ev.ID, &ev.RunID, &ev.Seq, &ev.BatchID, &ev.InvocationID, &ev.Type, &payload, &ev.Classification, &created); err != nil {
			return nil, err
		}
		ev.Payload = json.RawMessage(payload)
		if ev.Classification == "" {
			ev.Classification = "internal"
		}
		ev.CreatedAt, _ = parseTime(created)
		ev.Persistent = true
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (db *DB) CommitInvocation(ctx context.Context, runID string, inv domain.Invocation, expectedVersion int64, ev storage.Event, artifacts ...storage.ToolImageArtifact) error {
	if !ev.Persistent {
		return domain.E(domain.CodeInvalidArgument, "invocation transition requires a persistent event")
	}
	result, err := json.Marshal(inv.Result)
	if err != nil {
		return err
	}
	args := inv.Arguments
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	dispatched := 0
	if inv.Dispatched {
		dispatched = 1
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := checkExecutionLease(ctx, tx, runID); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE tool_invocations
		SET status = ?, result_json = ?, version = ?, dispatched = ?, args_json = ?
		WHERE id = ? AND run_id = ? AND version = ?`,
		inv.Status, string(result), expectedVersion+1, dispatched, string(args), inv.ID, runID, expectedVersion)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.E(domain.CodeConflict, "invocation version conflict").WithRef(inv.ID)
	}
	if err := insertToolImageArtifacts(ctx, tx, runID, inv.ID, artifacts, db.now()); err != nil {
		return err
	}
	ev.RunID = runID
	ev.InvocationID = inv.ID
	ev.Persistent = true
	seq, err := insertEvent(ctx, tx, ev)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	db.eventCommitted(runID, seq)
	return nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRun(sc scanner, id string, path ...string) (storage.Run, error) {
	var r storage.Run
	var budget, errJSON, created, updated string
	var status, reason string
	var workspacePath sql.NullString
	err := sc.Scan(&r.ID, &r.ParentRunID, &r.ParentInvocationID, &r.SessionID, &r.TurnID, &r.WorkspaceID, &workspacePath, &r.ProjectID, &status, &reason, &budget, &r.Version, &r.FinalAnswer, &errJSON, &created, &updated, &r.WorktreeBaseSHA, &r.WorktreeBranch, &r.WorktreePath, &r.PlanMode, &r.PlanSourceRunID, &r.WorktreeState)
	if err != nil {
		return storage.Run{ID: r.ID}, mapErr(err, id, path...)
	}
	if workspacePath.Valid {
		r.WorkspacePath = workspacePath.String
	}
	r.Status = domain.RunStatus(status)
	r.WaitReason = domain.WaitReason(reason)
	if budget != "" {
		if err := json.Unmarshal([]byte(budget), &r.Budget); err != nil {
			return storage.Run{ID: r.ID}, err
		}
	}
	if errJSON != "" && errJSON != "null" {
		var de domain.Error
		if err := json.Unmarshal([]byte(errJSON), &de); err != nil {
			return storage.Run{ID: r.ID}, err
		}
		if de.Code != "" {
			r.Error = &de
		}
	}
	r.CreatedAt, _ = parseTime(created)
	r.UpdatedAt, _ = parseTime(updated)
	return r, nil
}

func marshalError(e *domain.Error) (string, error) {
	if e == nil {
		return "", nil
	}
	b, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// PruneRuns removes terminal runs (COMPLETED, FAILED, CANCELLED) updated before
// the cutoff and all associated child rows across all run-related tables.
// A zero time prunes nothing. All deletions run atomically in a single transaction,
// verified with PRAGMA foreign_key_check. If foreign key check fails, the transaction
// is rolled back and an error is returned. On commit, PRAGMA wal_checkpoint(TRUNCATE)
// is executed best-effort.
func (db *DB) PruneRuns(ctx context.Context, before time.Time) (storage.PruneRunsResult, error) {
	tables := map[string]int{
		"workspace_snapshots":    0,
		"checkpoints":            0,
		"events":                 0,
		"provider_continuations": 0,
		"model_response_items":   0,
		"model_responses":        0,
		"tool_image_artifacts":   0,
		"tool_invocations":       0,
		"tool_batches":           0,
		"steps":                  0,
		"run_leases":             0,
		"approvals":              0,
		"scoped_grants":          0,
		"idempotency_keys":       0,
		"summary_jobs":           0,
		"runs":                   0,
	}
	result := storage.PruneRunsResult{
		Tables: tables,
	}
	if before.IsZero() {
		return result, nil
	}

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	if _, err = tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS _prune_run_ids (id TEXT PRIMARY KEY)`); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM _prune_run_ids`); err != nil {
		return result, err
	}
	defer func() {
		_, _ = tx.ExecContext(ctx, `DROP TABLE IF EXISTS _prune_run_ids`)
	}()

	if _, err = tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS _prune_snapshot_ids (id TEXT PRIMARY KEY)`); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM _prune_snapshot_ids`); err != nil {
		return result, err
	}
	defer func() {
		_, _ = tx.ExecContext(ctx, `DROP TABLE IF EXISTS _prune_snapshot_ids`)
	}()

	res, err := tx.ExecContext(ctx, `
		INSERT INTO _prune_run_ids (id)
		SELECT id FROM runs
		WHERE status IN (?, ?, ?) AND updated_at < ?`,
		domain.RunCompleted, domain.RunFailed, domain.RunCancelled, formatTime(before))
	if err != nil {
		return result, err
	}
	nCandidates, err := res.RowsAffected()
	if err != nil {
		return result, err
	}
	result.RunsToDelete = int(nCandidates)

	if _, err = tx.ExecContext(ctx, `
		INSERT INTO _prune_snapshot_ids(id)
		SELECT ws.id FROM workspace_snapshots ws
		WHERE (
			CASE
				WHEN ws.run_id <> '' THEN ws.run_id
				WHEN ws.label LIKE 'rewind-safety/%' THEN substr(substr(ws.label, length('rewind-safety/') + 1), 1, instr(substr(ws.label, length('rewind-safety/') + 1), '/') - 1)
				WHEN ws.label LIKE 'run_%/%' THEN substr(ws.label, 1, instr(ws.label, '/') - 1)
				ELSE ''
			END IN (SELECT id FROM _prune_run_ids)
		) OR (
			CASE
				WHEN ws.run_id <> '' THEN ws.run_id
				WHEN ws.label LIKE 'rewind-safety/%' THEN substr(substr(ws.label, length('rewind-safety/') + 1), 1, instr(substr(ws.label, length('rewind-safety/') + 1), '/') - 1)
				WHEN ws.label LIKE 'run_%/%' THEN substr(ws.label, 1, instr(ws.label, '/') - 1)
				ELSE ''
			END <> ''
			AND NOT EXISTS (
				SELECT 1 FROM runs r WHERE r.id = CASE
					WHEN ws.run_id <> '' THEN ws.run_id
					WHEN ws.label LIKE 'rewind-safety/%' THEN substr(substr(ws.label, length('rewind-safety/') + 1), 1, instr(substr(ws.label, length('rewind-safety/') + 1), '/') - 1)
					WHEN ws.label LIKE 'run_%/%' THEN substr(ws.label, 1, instr(ws.label, '/') - 1)
					ELSE ''
				END
			)
		)`,
	); err != nil {
		return result, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM _prune_snapshot_ids`).Scan(&result.SnapshotsToDelete); err != nil {
		return result, err
	}
	if err = tx.QueryRowContext(ctx, `
		SELECT COUNT(1) FROM workspace_snapshots ws
		WHERE CASE
			WHEN ws.run_id <> '' THEN ws.run_id
			WHEN ws.label LIKE 'rewind-safety/%' THEN substr(substr(ws.label, length('rewind-safety/') + 1), 1, instr(substr(ws.label, length('rewind-safety/') + 1), '/') - 1)
			WHEN ws.label LIKE 'run_%/%' THEN substr(ws.label, 1, instr(ws.label, '/') - 1)
			ELSE ''
		END = ''`).Scan(&result.UnassignedRetained); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT `+pruneSnapshotColumns+`
		FROM workspace_snapshots WHERE id IN (SELECT id FROM _prune_snapshot_ids)
		ORDER BY workspace_id, id`)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		rec, scanErr := scanWorkspaceSnapshot(rows)
		if scanErr != nil {
			_ = rows.Close()
			return result, scanErr
		}
		result.Snapshots = append(result.Snapshots, rec)
	}
	if err = rows.Err(); err != nil {
		_ = rows.Close()
		return result, err
	}
	if err = rows.Close(); err != nil {
		return result, err
	}

	if result.SnapshotsToDelete == 0 && nCandidates == 0 {
		_ = tx.Rollback()
		return result, nil
	}

	del := func(table string, query string) error {
		r, e := tx.ExecContext(ctx, query)
		if e != nil {
			return fmt.Errorf("delete from %s: %w", table, e)
		}
		cnt, e := r.RowsAffected()
		if e != nil {
			return fmt.Errorf("rows affected %s: %w", table, e)
		}
		tables[table] = int(cnt)
		return nil
	}
	if _, err = tx.ExecContext(ctx, `
		UPDATE messages SET run_id = ''
		WHERE kind = 'input' AND run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}
	if err = del("messages", `
		DELETE FROM messages WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}

	// Row deletion is not the same as reclaiming a shadow Git ref. Record
	// the exact refs in the same transaction so a restart can retry safely.
	if result.SnapshotsToDelete > 0 {
		if err = enqueuePrunedSnapshots(ctx, tx); err != nil {
			return result, err
		}
	}
	// 1. Delete child rows of model_responses (provider_continuations, model_response_items)
	if err = del("workspace_snapshots", `DELETE FROM workspace_snapshots WHERE id IN (SELECT id FROM _prune_snapshot_ids)`); err != nil {
		return result, err
	}
	result.SnapshotsDeleted = tables["workspace_snapshots"]

	if err = del("provider_continuations", `
		DELETE FROM provider_continuations
		WHERE response_id IN (
			SELECT mr.id FROM model_responses mr JOIN _prune_run_ids p ON mr.run_id = p.id
		)`); err != nil {
		return result, err
	}
	if err = del("model_response_items", `
		DELETE FROM model_response_items
		WHERE response_id IN (
			SELECT mr.id FROM model_responses mr JOIN _prune_run_ids p ON mr.run_id = p.id
		)`); err != nil {
		return result, err
	}

	// 2. Delete model_responses
	if err = del("model_responses", `DELETE FROM model_responses WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}

	// 3. Delete image artifact metadata before its invocation parents, then
	// remove the out-of-line files after the database commit succeeds. A
	// pre-migration legacy database used by upgrade tests may not have the
	// table yet; migration adds it before normal use.
	var imageTable int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name='tool_image_artifacts'`).Scan(&imageTable); err != nil {
		return result, err
	}
	if imageTable == 1 {
		if err = del("tool_image_artifacts", `DELETE FROM tool_image_artifacts WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
			return result, err
		}
	}
	if err = del("tool_invocations", `DELETE FROM tool_invocations WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}
	if err = del("tool_batches", `DELETE FROM tool_batches WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}

	// 4. Delete steps, events, checkpoints, run_leases
	if err = del("steps", `DELETE FROM steps WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}
	if err = del("events", `DELETE FROM events WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}
	if err = del("checkpoints", `DELETE FROM checkpoints WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}
	if err = del("run_leases", `DELETE FROM run_leases WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}

	// 5. Delete tables with run_id but no foreign key constraints
	if err = del("approvals", `DELETE FROM approvals WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}
	if err = del("scoped_grants", `DELETE FROM scoped_grants WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}
	if err = del("idempotency_keys", `DELETE FROM idempotency_keys WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}
	if err = del("summary_jobs", `DELETE FROM summary_jobs WHERE run_id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}

	// 6. Delete runs
	if err = del("runs", `DELETE FROM runs WHERE id IN (SELECT id FROM _prune_run_ids)`); err != nil {
		return result, err
	}
	result.RunsDeleted = tables["runs"]

	// Drop temp table before checking FK
	if _, err = tx.ExecContext(ctx, `DROP TABLE IF EXISTS _prune_snapshot_ids`); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, `DROP TABLE IF EXISTS _prune_run_ids`); err != nil {
		return result, err
	}

	// 7. PRAGMA foreign_key_check inside the transaction
	fkRows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return result, fmt.Errorf("pragma foreign_key_check: %w", err)
	}
	var violations []string
	for fkRows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int
		if err = fkRows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			_ = fkRows.Close()
			return result, fmt.Errorf("scan foreign_key_check: %w", err)
		}
		violations = append(violations, fmt.Sprintf("table=%s, rowid=%v, parent=%s, fkid=%d", table, rowid, parent, fkid))
	}
	if err = fkRows.Err(); err != nil {
		_ = fkRows.Close()
		return result, fmt.Errorf("foreign_key_check rows: %w", err)
	}
	_ = fkRows.Close()

	if len(violations) > 0 {
		err = fmt.Errorf("foreign key check failed: %s", strings.Join(violations, "; "))
		return result, err
	}

	// 8. Commit transaction
	if err = tx.Commit(); err != nil {
		return result, err
	}

	db.cleanupImages(context.WithoutCancel(ctx))

	// 9. Best-effort PRAGMA wal_checkpoint(TRUNCATE) after commit
	var busy, logPages, checkpointedPages int
	if cpErr := db.sql.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logPages, &checkpointedPages); cpErr != nil {
		result.WALCheckpoint = fmt.Sprintf("failed: %v", cpErr)
	} else if busy != 0 {
		result.WALCheckpoint = "busy"
	} else {
		result.WALCheckpoint = "ok"
	}

	return result, nil
}

// PreviewPruneRuns reports the rows and snapshots a prune would select without
// changing persistent database state.
func (db *DB) PreviewPruneRuns(ctx context.Context, before time.Time) (storage.PruneRunsResult, error) {
	result := storage.PruneRunsResult{Tables: map[string]int{"workspace_snapshots": 0, "runs": 0}}
	if before.IsZero() {
		return result, nil
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE _prune_run_ids (id TEXT PRIMARY KEY)`); err != nil {
		return result, err
	}
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE _prune_snapshot_ids (id TEXT PRIMARY KEY)`); err != nil {
		return result, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO _prune_run_ids(id) SELECT id FROM runs WHERE status IN (?, ?, ?) AND updated_at < ?`,
		domain.RunCompleted, domain.RunFailed, domain.RunCancelled, formatTime(before))
	if err != nil {
		return result, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return result, err
	}
	result.RunsToDelete = int(n)
	result.Tables["runs"] = int(n)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO _prune_snapshot_ids(id)
		SELECT ws.id FROM workspace_snapshots ws
		WHERE (
			CASE
				WHEN ws.run_id <> '' THEN ws.run_id
				WHEN ws.label LIKE 'rewind-safety/%' THEN substr(substr(ws.label, length('rewind-safety/') + 1), 1, instr(substr(ws.label, length('rewind-safety/') + 1), '/') - 1)
				WHEN ws.label LIKE 'run_%/%' THEN substr(ws.label, 1, instr(ws.label, '/') - 1)
				ELSE ''
			END IN (SELECT id FROM _prune_run_ids)
		) OR (
			CASE
				WHEN ws.run_id <> '' THEN ws.run_id
				WHEN ws.label LIKE 'rewind-safety/%' THEN substr(substr(ws.label, length('rewind-safety/') + 1), 1, instr(substr(ws.label, length('rewind-safety/') + 1), '/') - 1)
				WHEN ws.label LIKE 'run_%/%' THEN substr(ws.label, 1, instr(ws.label, '/') - 1)
				ELSE ''
			END <> ''
			AND NOT EXISTS (
				SELECT 1 FROM runs r WHERE r.id = CASE
					WHEN ws.run_id <> '' THEN ws.run_id
					WHEN ws.label LIKE 'rewind-safety/%' THEN substr(substr(ws.label, length('rewind-safety/') + 1), 1, instr(substr(ws.label, length('rewind-safety/') + 1), '/') - 1)
					WHEN ws.label LIKE 'run_%/%' THEN substr(ws.label, 1, instr(ws.label, '/') - 1)
					ELSE ''
				END
			)
		)`); err != nil {
		return result, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM _prune_snapshot_ids`).Scan(&result.SnapshotsToDelete); err != nil {
		return result, err
	}
	result.Tables["workspace_snapshots"] = result.SnapshotsToDelete
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM workspace_snapshots ws WHERE CASE
		WHEN ws.run_id <> '' THEN ws.run_id
		WHEN ws.label LIKE 'rewind-safety/%' THEN substr(substr(ws.label, length('rewind-safety/') + 1), 1, instr(substr(ws.label, length('rewind-safety/') + 1), '/') - 1)
		WHEN ws.label LIKE 'run_%/%' THEN substr(ws.label, 1, instr(ws.label, '/') - 1)
		ELSE '' END = ''`).Scan(&result.UnassignedRetained); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+pruneSnapshotColumns+` FROM workspace_snapshots WHERE id IN (SELECT id FROM _prune_snapshot_ids) ORDER BY workspace_id, id`)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		rec, scanErr := scanWorkspaceSnapshot(rows)
		if scanErr != nil {
			_ = rows.Close()
			return result, scanErr
		}
		result.Snapshots = append(result.Snapshots, rec)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return result, err
	}
	if err := rows.Close(); err != nil {
		return result, err
	}
	return result, nil
}
