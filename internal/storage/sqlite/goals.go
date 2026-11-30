package sqlite

import (
	"context"
	"database/sql"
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
		return storage.Goal{}, mapErr(err, sessionID)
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
		return storage.Goal{}, mapErr(err, g.ID)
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
