package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	sqlitedriver "modernc.org/sqlite"
)

const goalColumns = `id, session_id, objective, success_criteria, status, max_turns, max_seconds, max_tokens,
 turns_used, seconds_used, tokens_used, blocker_streak, last_blocker, last_run_id, last_verdict, pause_reason,
 version, created_at, updated_at`

func scanGoal(sc scanner) (storage.Goal, error) {
	var g storage.Goal
	var status, created, updated string
	err := sc.Scan(&g.ID, &g.SessionID, &g.Objective, &g.SuccessCriteria, &status, &g.MaxTurns, &g.MaxSeconds, &g.MaxTokens,
		&g.TurnsUsed, &g.SecondsUsed, &g.TokensUsed, &g.BlockerStreak, &g.LastBlocker, &g.LastRunID, &g.LastVerdict, &g.PauseReason,
		&g.Version, &created, &updated)
	if err != nil {
		return storage.Goal{}, err
	}
	g.Status = storage.GoalStatus(status)
	if g.CreatedAt, err = parseTime(created); err != nil {
		return storage.Goal{}, err
	}
	if g.UpdatedAt, err = parseTime(updated); err != nil {
		return storage.Goal{}, err
	}
	return g, nil
}

type goalRowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readGoal(ctx context.Context, reader goalRowReader, query string, args ...any) (storage.Goal, error) {
	return scanGoal(reader.QueryRowContext(ctx, query, args...))
}

func normalizeGoal(g storage.Goal) storage.Goal {
	g.Objective = strings.TrimSpace(g.Objective)
	return g
}

func isSQLiteConstraint(err error) bool {
	var se *sqlitedriver.Error
	// SQLite extended constraint codes keep SQLITE_CONSTRAINT (19) in their low byte.
	return errors.As(err, &se) && se.Code()&0xff == 19
}

// CreateGoal inserts a new goal. The partial unique index enforces the
// one-open-goal rule even when two servers share one database file.
func (db *DB) CreateGoal(ctx context.Context, g storage.Goal) (storage.Goal, error) {
	g = normalizeGoal(g)
	if g.ID == "" {
		g.ID = domain.NewID("goal_")
	}
	if g.Status == "" {
		g.Status = storage.GoalStatusActive
	}
	if g.Version == 0 {
		g.Version = 1
	}
	if g.CreatedAt.IsZero() {
		g.CreatedAt = db.now()
	}
	if g.UpdatedAt.IsZero() {
		g.UpdatedAt = g.CreatedAt
	}
	if g.SessionID == "" {
		return storage.Goal{}, domain.E(domain.CodeInvalidArgument, "缺少会话标识")
	}
	if err := storage.ValidateGoal(g); err != nil {
		return storage.Goal{}, err
	}
	if _, err := db.GetSession(ctx, g.SessionID); err != nil {
		return storage.Goal{}, err
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.Goal{}, err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `INSERT INTO session_goals(`+goalColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		g.ID, g.SessionID, g.Objective, g.SuccessCriteria, string(g.Status), g.MaxTurns, g.MaxSeconds, g.MaxTokens,
		g.TurnsUsed, g.SecondsUsed, g.TokensUsed, g.BlockerStreak, g.LastBlocker, g.LastRunID, g.LastVerdict, g.PauseReason,
		g.Version, formatTime(g.CreatedAt), formatTime(g.UpdatedAt))
	if err != nil {
		if isSQLiteConstraint(err) {
			return storage.Goal{}, domain.E(domain.CodeConflict, "此会话已有未结束的目标")
		}
		return storage.Goal{}, err
	}
	created, err := readGoal(ctx, tx, "SELECT "+goalColumns+" FROM session_goals WHERE id=?", g.ID)
	if err != nil {
		return storage.Goal{}, err
	}
	return created, tx.Commit()
}

// CurrentGoal returns the open goal first, falling back to the latest terminal
// goal so the client can continue to display the last outcome.
func (db *DB) CurrentGoal(ctx context.Context, sessionID string) (storage.Goal, error) {
	if _, err := db.GetSession(ctx, sessionID); err != nil {
		return storage.Goal{}, err
	}
	g, err := readGoal(ctx, db.sql, "SELECT "+goalColumns+` FROM session_goals WHERE session_id=?
 ORDER BY CASE WHEN status IN ('complete','cleared') THEN 1 ELSE 0 END, updated_at DESC, created_at DESC, rowid DESC LIMIT 1`, sessionID)
	if err != nil {
		return storage.Goal{}, mapErr(err, sessionID, db.path)
	}
	return g, nil
}

// UpdateGoal replaces one goal's mutable fields using optimistic concurrency.
// Session and creation time are immutable; version in g is input metadata only.
func (db *DB) UpdateGoal(ctx context.Context, g storage.Goal, expectedVersion int64) (storage.Goal, error) {
	g = normalizeGoal(g)
	if expectedVersion < 1 {
		return storage.Goal{}, domain.E(domain.CodeInvalidArgument, "缺少目标版本")
	}
	if g.ID == "" {
		return storage.Goal{}, domain.E(domain.CodeInvalidArgument, "缺少目标标识")
	}
	if err := storage.ValidateGoal(g); err != nil {
		return storage.Goal{}, err
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.Goal{}, err
	}
	defer func() { _ = tx.Rollback() }()
	current, err := readGoal(ctx, tx, "SELECT "+goalColumns+" FROM session_goals WHERE id=?", g.ID)
	if err != nil {
		return storage.Goal{}, mapErr(err, g.ID, db.path)
	}
	if current.Version != expectedVersion {
		return storage.Goal{}, domain.E(domain.CodeConflict, "目标已被修改，请刷新后重试")
	}
	if g.SessionID == "" {
		g.SessionID = current.SessionID
	}
	if g.SessionID != current.SessionID {
		return storage.Goal{}, domain.E(domain.CodeInvalidArgument, "目标不能移动到其他会话")
	}
	res, err := tx.ExecContext(ctx, `UPDATE session_goals SET objective=?, success_criteria=?, status=?, max_turns=?, max_seconds=?, max_tokens=?,
 turns_used=?, seconds_used=?, tokens_used=?, blocker_streak=?, last_blocker=?, last_run_id=?, last_verdict=?, pause_reason=?,
 version=version+1, updated_at=? WHERE id=? AND version=?`,
		g.Objective, g.SuccessCriteria, string(g.Status), g.MaxTurns, g.MaxSeconds, g.MaxTokens,
		g.TurnsUsed, g.SecondsUsed, g.TokensUsed, g.BlockerStreak, g.LastBlocker, g.LastRunID, g.LastVerdict, g.PauseReason,
		formatTime(db.now()), g.ID, expectedVersion)
	if err != nil {
		if isSQLiteConstraint(err) {
			return storage.Goal{}, domain.E(domain.CodeConflict, "此会话已有未结束的目标")
		}
		return storage.Goal{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return storage.Goal{}, err
	}
	if n != 1 {
		return storage.Goal{}, domain.E(domain.CodeConflict, "目标已被修改，请刷新后重试")
	}
	updated, err := readGoal(ctx, tx, "SELECT "+goalColumns+" FROM session_goals WHERE id=?", g.ID)
	if err != nil {
		return storage.Goal{}, err
	}
	return updated, tx.Commit()
}

// PauseActiveGoals is the startup safety stop. It deliberately does not touch
// paused, blocked, budget-limited, or terminal goals.
func (db *DB) PauseActiveGoals(ctx context.Context, reason string, now time.Time) (int, error) {
	if strings.TrimSpace(reason) == "" {
		return 0, domain.E(domain.CodeInvalidArgument, "缺少暂停原因")
	}
	res, err := db.sql.ExecContext(ctx, `UPDATE session_goals SET status='paused', pause_reason=?, version=version+1, updated_at=?
 WHERE status IN ('active','waiting')`, reason, formatTime(now))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

const goalRunColumns = `run_id, goal_id, session_id, seq, trigger, goal_version, objective_hash, accounted, outcome,
 report_status, report_summary, report_blocker, report_evidence, verdict, verdict_reason, verdict_missing,
 verifier_model, verifier_tokens, created_at`

// goalRunInsertColumns omits verification/report fields added by later
// migrations so their database defaults apply to a newly reserved turn.
const goalRunInsertColumns = `run_id, goal_id, session_id, seq, trigger, goal_version, objective_hash, accounted, outcome,
 report_status, report_summary, report_blocker, created_at`

func scanGoalRun(sc scanner) (storage.GoalRun, error) {
	var gr storage.GoalRun
	var created, evidenceJSON, missingJSON string
	var accounted int
	err := sc.Scan(&gr.RunID, &gr.GoalID, &gr.SessionID, &gr.Seq, &gr.Trigger, &gr.GoalVersion, &gr.ObjectiveHash, &accounted,
		&gr.Outcome, &gr.ReportStatus, &gr.ReportSummary, &gr.ReportBlocker, &evidenceJSON, &gr.Verdict, &gr.VerdictReason,
		&missingJSON, &gr.VerifierModel, &gr.VerifierTokens, &created)
	if err != nil {
		return storage.GoalRun{}, err
	}
	gr.Accounted = accounted != 0
	if evidenceJSON != "" {
		if err := json.Unmarshal([]byte(evidenceJSON), &gr.ReportEvidence); err != nil {
			return storage.GoalRun{}, err
		}
	}
	if missingJSON != "" {
		if err := json.Unmarshal([]byte(missingJSON), &gr.VerdictMissing); err != nil {
			return storage.GoalRun{}, err
		}
	}
	if gr.CreatedAt, err = parseTime(created); err != nil {
		return storage.GoalRun{}, err
	}
	return gr, nil
}

func readGoalRun(ctx context.Context, reader goalRowReader, query string, args ...any) (storage.GoalRun, error) {
	return scanGoalRun(reader.QueryRowContext(ctx, query, args...))
}

func validGoalRunTrigger(trigger string) bool {
	switch trigger {
	case storage.GoalTriggerStart, storage.GoalTriggerContinue, storage.GoalTriggerUser, storage.GoalTriggerWrapUp:
		return true
	}
	return false
}

// ListGoalsForRunner returns goals that can drive work plus open goals whose
// latest link still needs exactly-once accounting. The second class matters
// when a user pauses a goal while its last run is still executing.
func (db *DB) ListGoalsForRunner(ctx context.Context, limit int) ([]storage.Goal, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := db.sql.QueryContext(ctx, "SELECT "+goalColumns+` FROM session_goals
 WHERE status IN ('active','waiting')
    OR (status='budget_limited' AND tokens_used < max_tokens AND pause_reason != 'goal_tokens' AND NOT EXISTS (
      SELECT 1 FROM goal_runs gr JOIN runs r ON r.id=gr.run_id
      WHERE gr.goal_id=session_goals.id AND gr.trigger='wrap_up'))
    OR EXISTS (SELECT 1 FROM goal_runs open_gr WHERE open_gr.goal_id=session_goals.id AND open_gr.accounted=0)
 ORDER BY updated_at ASC, id ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]storage.Goal, 0)
	for rows.Next() {
		goal, err := scanGoal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, goal)
	}
	return out, rows.Err()
}

func countTx(ctx context.Context, tx *sql.Tx, query string, args ...any) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, query, args...).Scan(&n)
	return n, err
}

// ReserveGoalTurn is the compare-and-swap admission control for autonomous
// goal work. Eligibility failure is a normal false result, not an error.
func (db *DB) ReserveGoalTurn(ctx context.Context, in storage.GoalTurnReservationRequest) (storage.GoalTurnReservation, error) {
	if in.GoalID == "" || in.RunID == "" || in.ExpectedVersion < 1 || !validGoalRunTrigger(in.Trigger) || in.Trigger == storage.GoalTriggerUser {
		return storage.GoalTurnReservation{}, domain.E(domain.CodeInvalidArgument, "目标轮次预留参数无效")
	}
	if in.Now.IsZero() {
		in.Now = db.now()
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.GoalTurnReservation{}, err
	}
	defer func() { _ = tx.Rollback() }()
	goal, err := readGoal(ctx, tx, "SELECT "+goalColumns+" FROM session_goals WHERE id=?", in.GoalID)
	if err != nil {
		return storage.GoalTurnReservation{}, mapErr(err, in.GoalID, db.path)
	}
	eligible := goal.Version == in.ExpectedVersion &&
		((goal.Status == storage.GoalStatusActive && (in.Trigger == storage.GoalTriggerStart || in.Trigger == storage.GoalTriggerContinue)) ||
			(goal.Status == storage.GoalStatusBudgetLimited && goal.TokensUsed < goal.MaxTokens && goal.PauseReason != "goal_tokens" && in.Trigger == storage.GoalTriggerWrapUp))
	if !eligible {
		return storage.GoalTurnReservation{}, nil
	}
	checks := []struct {
		query string
		args  []any
	}{
		{`SELECT COUNT(1) FROM runs WHERE session_id=? AND status IN ('RUNNING','WAITING')`, []any{goal.SessionID}},
		{`SELECT COUNT(1) FROM follow_ups WHERE session_id=? AND mode='next' AND status IN ('pending','starting')`, []any{goal.SessionID}},
		{`SELECT COUNT(1) FROM goal_runs WHERE goal_id=? AND outcome=''`, []any{goal.ID}},
	}
	for _, check := range checks {
		n, err := countTx(ctx, tx, check.query, check.args...)
		if err != nil {
			return storage.GoalTurnReservation{}, err
		}
		if n != 0 {
			return storage.GoalTurnReservation{}, nil
		}
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq),0)+1 FROM goal_runs WHERE goal_id=?`, goal.ID).Scan(&seq); err != nil {
		return storage.GoalTurnReservation{}, err
	}
	if in.Trigger == storage.GoalTriggerStart && seq != 1 {
		return storage.GoalTurnReservation{}, nil
	}
	hash := storage.GoalSpecHash(goal.Objective, goal.SuccessCriteria, storage.GoalLimits{MaxTurns: goal.MaxTurns, MaxSeconds: goal.MaxSeconds, MaxTokens: goal.MaxTokens})
	if _, err := tx.ExecContext(ctx, `INSERT INTO goal_runs(`+goalRunInsertColumns+`) VALUES(?,?,?,?,?,?,?,0,'','','','',?)`,
		in.RunID, goal.ID, goal.SessionID, seq, in.Trigger, goal.Version, hash, formatTime(in.Now)); err != nil {
		if isSQLiteConstraint(err) {
			return storage.GoalTurnReservation{}, nil
		}
		return storage.GoalTurnReservation{}, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE session_goals SET version=version+1,last_run_id=?,updated_at=? WHERE id=? AND version=?`,
		in.RunID, formatTime(in.Now), goal.ID, in.ExpectedVersion)
	if err != nil {
		return storage.GoalTurnReservation{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return storage.GoalTurnReservation{}, err
	}
	if n != 1 {
		return storage.GoalTurnReservation{}, nil
	}
	updated, err := readGoal(ctx, tx, "SELECT "+goalColumns+" FROM session_goals WHERE id=?", goal.ID)
	if err != nil {
		return storage.GoalTurnReservation{}, err
	}
	link, err := readGoalRun(ctx, tx, "SELECT "+goalRunColumns+" FROM goal_runs WHERE run_id=?", in.RunID)
	if err != nil {
		return storage.GoalTurnReservation{}, err
	}
	if err := tx.Commit(); err != nil {
		return storage.GoalTurnReservation{}, err
	}
	return storage.GoalTurnReservation{Goal: updated, Run: link, Reserved: true}, nil
}

func (db *DB) LatestGoalRun(ctx context.Context, goalID string) (storage.GoalRun, bool, error) {
	gr, err := readGoalRun(ctx, db.sql, "SELECT "+goalRunColumns+` FROM goal_runs WHERE goal_id=? ORDER BY seq DESC LIMIT 1`, goalID)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.GoalRun{}, false, nil
	}
	return gr, err == nil, err
}

func (db *DB) GoalRunForRun(ctx context.Context, runID string) (storage.GoalRun, bool, error) {
	gr, err := readGoalRun(ctx, db.sql, "SELECT "+goalRunColumns+" FROM goal_runs WHERE run_id=?", runID)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.GoalRun{}, false, nil
	}
	return gr, err == nil, err
}

func (db *DB) ListGoalRuns(ctx context.Context, sessionID string, limit int) ([]storage.GoalRun, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := db.sql.QueryContext(ctx, "SELECT "+goalRunColumns+` FROM goal_runs WHERE session_id=? ORDER BY seq ASC, created_at ASC, run_id ASC LIMIT ?`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]storage.GoalRun, 0)
	for rows.Next() {
		gr, err := scanGoalRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, gr)
	}
	return out, rows.Err()
}

func linkGoalUserRunTx(ctx context.Context, tx *sql.Tx, run storage.Run, now time.Time) (bool, error) {
	if run.ID == "" || run.SessionID == "" || run.ParentRunID != "" || run.PlanMode || run.PlanSourceRunID != "" {
		return false, nil
	}
	var goalID, objective, criteria string
	var version, maxTurns, maxSeconds, maxTokens int64
	err := tx.QueryRowContext(ctx, `SELECT id,version,objective,success_criteria,max_turns,max_seconds,max_tokens FROM session_goals
 WHERE session_id=? AND status IN ('active','waiting') ORDER BY updated_at DESC LIMIT 1`, run.SessionID).
		Scan(&goalID, &version, &objective, &criteria, &maxTurns, &maxSeconds, &maxTokens)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	linked, err := countTx(ctx, tx, `SELECT COUNT(1) FROM goal_runs WHERE run_id=?`, run.ID)
	if err != nil || linked > 0 {
		return false, err
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq),0)+1 FROM goal_runs WHERE goal_id=?`, goalID).Scan(&seq); err != nil {
		return false, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	hash := storage.GoalSpecHash(objective, criteria, storage.GoalLimits{MaxTurns: maxTurns, MaxSeconds: maxSeconds, MaxTokens: maxTokens})
	_, err = tx.ExecContext(ctx, `INSERT INTO goal_runs(`+goalRunInsertColumns+`) VALUES(?,?,?,?,?,?,?,0,'','','','',?)`,
		run.ID, goalID, run.SessionID, seq, storage.GoalTriggerUser, version, hash, formatTime(now))
	return err == nil, err
}

func (db *DB) LinkGoalUserRun(ctx context.Context, run storage.Run, now time.Time) (bool, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	linked, err := linkGoalUserRunTx(ctx, tx, run, now)
	if err != nil || !linked {
		return linked, err
	}
	return true, tx.Commit()
}

func (db *DB) RecordGoalReport(ctx context.Context, runID, status, summary, blocker string, evidence []storage.GoalEvidenceItem) (storage.GoalRun, error) {
	if status != "complete" && status != "blocked" {
		return storage.GoalRun{}, domain.E(domain.CodeInvalidArgument, "update_goal status must be complete or blocked")
	}
	if len(summary) > 8192 || len(blocker) > 2048 {
		return storage.GoalRun{}, domain.E(domain.CodeInvalidArgument, "目标报告过长")
	}
	evidenceJSON := ""
	if len(evidence) > 0 {
		raw, err := json.Marshal(evidence)
		if err != nil {
			return storage.GoalRun{}, err
		}
		if len(raw) > 32768 {
			return storage.GoalRun{}, domain.E(domain.CodeInvalidArgument, "目标证据过长")
		}
		evidenceJSON = string(raw)
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.GoalRun{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := readGoalRun(ctx, tx, "SELECT "+goalRunColumns+" FROM goal_runs WHERE run_id=?", runID); err != nil {
		return storage.GoalRun{}, mapErr(err, runID, db.path)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE goal_runs SET report_status=?,report_summary=?,report_blocker=?,report_evidence=? WHERE run_id=?`, status, summary, blocker, evidenceJSON, runID); err != nil {
		return storage.GoalRun{}, err
	}
	gr, err := readGoalRun(ctx, tx, "SELECT "+goalRunColumns+" FROM goal_runs WHERE run_id=?", runID)
	if err != nil {
		return storage.GoalRun{}, err
	}
	return gr, tx.Commit()
}

func validGoalVerdict(verdict string) bool {
	switch verdict {
	case "met", "not_met", "impossible":
		return true
	}
	return false
}

// BeginGoalVerification reserves verification before the model call. The
// pending marker survives crashes; the runner turns an orphaned pending marker
// into a fail-closed not_met verdict instead of calling the verifier again.
func (db *DB) BeginGoalVerification(ctx context.Context, runID string) (storage.GoalRun, bool, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.GoalRun{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	gr, err := readGoalRun(ctx, tx, "SELECT "+goalRunColumns+" FROM goal_runs WHERE run_id=?", runID)
	if err != nil {
		return storage.GoalRun{}, false, mapErr(err, runID, db.path)
	}
	if gr.Verdict != "" {
		return gr, false, tx.Commit()
	}
	res, err := tx.ExecContext(ctx, `UPDATE goal_runs SET verdict='pending' WHERE run_id=? AND verdict=''`, runID)
	if err != nil {
		return storage.GoalRun{}, false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return storage.GoalRun{}, false, err
	}
	gr, err = readGoalRun(ctx, tx, "SELECT "+goalRunColumns+" FROM goal_runs WHERE run_id=?", runID)
	if err != nil {
		return storage.GoalRun{}, false, err
	}
	return gr, n == 1, tx.Commit()
}

func (db *DB) RecordGoalVerdict(ctx context.Context, runID string, verdict storage.GoalVerdictRecord) (storage.GoalRun, error) {
	if !validGoalVerdict(verdict.Verdict) {
		return storage.GoalRun{}, domain.E(domain.CodeInvalidArgument, "目标核验结论无效")
	}
	if len(verdict.Reason) > 8192 || len(verdict.Model) > 256 {
		return storage.GoalRun{}, domain.E(domain.CodeInvalidArgument, "目标核验结果过长")
	}
	missingJSON, err := json.Marshal(verdict.Missing)
	if err != nil {
		return storage.GoalRun{}, err
	}
	if len(missingJSON) > 8192 {
		return storage.GoalRun{}, domain.E(domain.CodeInvalidArgument, "目标核验缺失项过长")
	}
	tokens := int64(verdict.VerifierUsage.InputTokens + verdict.VerifierUsage.OutputTokens)
	if tokens < 0 {
		tokens = 0
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.GoalRun{}, err
	}
	defer func() { _ = tx.Rollback() }()
	gr, err := readGoalRun(ctx, tx, "SELECT "+goalRunColumns+" FROM goal_runs WHERE run_id=?", runID)
	if err != nil {
		return storage.GoalRun{}, mapErr(err, runID, db.path)
	}
	if validGoalVerdict(gr.Verdict) {
		return gr, tx.Commit()
	}
	res, err := tx.ExecContext(ctx, `UPDATE goal_runs SET verdict=?,verdict_reason=?,verdict_missing=?,verifier_model=?,verifier_tokens=? WHERE run_id=? AND verdict IN ('','pending')`,
		verdict.Verdict, verdict.Reason, string(missingJSON), verdict.Model, tokens, runID)
	if err != nil {
		return storage.GoalRun{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return storage.GoalRun{}, err
	}
	if n == 1 && (verdict.VerifierUsage.InputTokens != 0 || verdict.VerifierUsage.OutputTokens != 0 || verdict.VerifierUsage.CostUSD != 0) {
		var parentID string
		if err := tx.QueryRowContext(ctx, `SELECT parent_run_id FROM runs WHERE id=?`, runID).Scan(&parentID); err != nil {
			return storage.GoalRun{}, mapErr(err, runID, db.path)
		}
		when := formatTime(db.now())
		for _, id := range []string{runID, parentID} {
			if id == "" {
				continue
			}
			budget, err := loadBudget(ctx, tx, id, db.path)
			if err != nil {
				return storage.GoalRun{}, err
			}
			if err := saveBudget(ctx, tx, id, budget.AddUsage(verdict.VerifierUsage), when); err != nil {
				return storage.GoalRun{}, err
			}
		}
	}
	gr, err = readGoalRun(ctx, tx, "SELECT "+goalRunColumns+" FROM goal_runs WHERE run_id=?", runID)
	if err != nil {
		return storage.GoalRun{}, err
	}
	return gr, tx.Commit()
}

func (db *DB) ApplyGoalRunOutcome(ctx context.Context, patch storage.GoalRunOutcomePatch) (storage.GoalRunAccounting, error) {
	if patch.RunID == "" || patch.ExpectedVersion < 1 || !storage.ValidGoalStatus(patch.Status) || patch.BlockerStreak < 0 {
		return storage.GoalRunAccounting{}, domain.E(domain.CodeInvalidArgument, "目标结算参数无效")
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.GoalRunAccounting{}, err
	}
	defer func() { _ = tx.Rollback() }()
	gr, err := readGoalRun(ctx, tx, "SELECT "+goalRunColumns+" FROM goal_runs WHERE run_id=?", patch.RunID)
	if err != nil {
		return storage.GoalRunAccounting{}, mapErr(err, patch.RunID, db.path)
	}
	goal, err := readGoal(ctx, tx, "SELECT "+goalColumns+" FROM session_goals WHERE id=?", gr.GoalID)
	if err != nil {
		return storage.GoalRunAccounting{}, err
	}
	if gr.Accounted {
		return storage.GoalRunAccounting{Goal: goal, Run: gr, Applied: false}, nil
	}
	run, err := scanRun(tx.QueryRowContext(ctx, `SELECT id, parent_run_id, parent_invocation_id, session_id, turn_id, workspace_id, workspace_path, project_id, status, wait_reason, budget_json, version, final_answer, error_json, created_at, updated_at, worktree_base_sha, worktree_branch, worktree_path, plan_mode, plan_source_run_id, worktree_state FROM runs WHERE id=?`, patch.RunID), patch.RunID, db.path)
	if err != nil {
		return storage.GoalRunAccounting{}, err
	}
	if !domain.TerminalRun(run.Status) {
		return storage.GoalRunAccounting{}, domain.E(domain.CodeConflict, "目标运行尚未结束")
	}
	if goal.Version != patch.ExpectedVersion {
		return storage.GoalRunAccounting{}, domain.E(domain.CodeConflict, "目标已被修改，请刷新后重试")
	}
	turns := int64(1)
	if gr.Trigger == storage.GoalTriggerWrapUp {
		turns = 0
	}
	seconds := int64(run.UpdatedAt.Sub(run.CreatedAt).Seconds())
	if seconds < 0 {
		seconds = 0
	}
	tokens := run.Budget.UsedInputTokens + run.Budget.UsedOutputTokens
	if tokens < 0 {
		tokens = 0
	}
	now := formatTime(db.now())
	res, err := tx.ExecContext(ctx, `UPDATE session_goals SET status=?,blocker_streak=?,last_blocker=?,last_verdict=?,pause_reason=?,
 turns_used=turns_used+?,seconds_used=seconds_used+?,tokens_used=tokens_used+?,version=version+1,updated_at=?
 WHERE id=? AND version=?`, string(patch.Status), patch.BlockerStreak, patch.LastBlocker, patch.LastVerdict, patch.PauseReason,
		turns, seconds, tokens, now, goal.ID, patch.ExpectedVersion)
	if err != nil {
		return storage.GoalRunAccounting{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return storage.GoalRunAccounting{}, err
	}
	if n != 1 {
		return storage.GoalRunAccounting{}, domain.E(domain.CodeConflict, "目标已被修改，请刷新后重试")
	}
	res, err = tx.ExecContext(ctx, `UPDATE goal_runs SET accounted=1,outcome=? WHERE run_id=? AND accounted=0`, string(run.Status), patch.RunID)
	if err != nil {
		return storage.GoalRunAccounting{}, err
	}
	n, err = res.RowsAffected()
	if err != nil {
		return storage.GoalRunAccounting{}, err
	}
	if n != 1 {
		return storage.GoalRunAccounting{}, domain.E(domain.CodeConflict, "目标运行已被结算")
	}
	updated, err := readGoal(ctx, tx, "SELECT "+goalColumns+" FROM session_goals WHERE id=?", goal.ID)
	if err != nil {
		return storage.GoalRunAccounting{}, err
	}
	gr, err = readGoalRun(ctx, tx, "SELECT "+goalRunColumns+" FROM goal_runs WHERE run_id=?", patch.RunID)
	if err != nil {
		return storage.GoalRunAccounting{}, err
	}
	if err := tx.Commit(); err != nil {
		return storage.GoalRunAccounting{}, err
	}
	return storage.GoalRunAccounting{Goal: updated, Run: gr, Applied: true}, nil
}

func (db *DB) MarkGoalRunStartFailed(ctx context.Context, runID string) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	exists, err := countTx(ctx, tx, `SELECT COUNT(1) FROM runs WHERE id=?`, runID)
	if err != nil {
		return err
	}
	if exists != 0 {
		return domain.E(domain.CodeConflict, "目标运行已经创建")
	}
	_, err = tx.ExecContext(ctx, `UPDATE goal_runs SET accounted=1,outcome='start_failed' WHERE run_id=? AND outcome=''`, runID)
	if err != nil {
		return err
	}
	return tx.Commit()
}
