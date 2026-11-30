package sqlite

import (
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func createGoalFixture(t *testing.T, db *DB, sessionID string, status storage.GoalStatus) storage.Goal {
	t.Helper()
	ctx := t.Context()
	if _, err := db.GetSession(ctx, sessionID); domain.IsCode(err, domain.CodeNotFound) {
		if err := db.CreateSession(ctx, storage.Session{ID: sessionID}); err != nil {
			t.Fatal(err)
		}
	}
	limits := storage.DefaultGoalLimits()
	goal := storage.Goal{
		SessionID: sessionID,
		Objective: "finish the migration for " + sessionID,
		Status:    status,
		MaxTurns:  limits.MaxTurns, MaxSeconds: limits.MaxSeconds, MaxTokens: limits.MaxTokens,
	}
	created, err := db.CreateGoal(ctx, goal)
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func TestGoalMigrationCreatesTableAndIndexes(t *testing.T) {
	db := openTest(t)
	ctx := t.Context()
	var tableSQL, openIndexSQL, statusIndexSQL string
	if err := db.sql.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='session_goals'`).Scan(&tableSQL); err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"ON DELETE CASCADE", "pause_reason", "CHECK(status IN ('active','paused','waiting','blocked','budget_limited','complete','cleared'))"} {
		if !strings.Contains(tableSQL, fragment) {
			t.Errorf("table schema missing %q: %s", fragment, tableSQL)
		}
	}
	if err := db.sql.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='index' AND name='session_goal_open'`).Scan(&openIndexSQL); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(openIndexSQL, "WHERE status NOT IN ('complete','cleared')") {
		t.Fatalf("open-goal index is not partial: %s", openIndexSQL)
	}
	if err := db.sql.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='index' AND name='session_goal_status'`).Scan(&statusIndexSQL); err != nil {
		t.Fatal(err)
	}
}

func TestGoalCreateCurrentUpdateRoundTripAndVersionConflict(t *testing.T) {
	db := openTest(t)
	ctx := t.Context()
	at := time.Date(2026, 11, 30, 10, 0, 0, 123456789, time.UTC)
	db.now = func() time.Time { return at }
	if err := db.CreateSession(ctx, storage.Session{ID: "ses_goal"}); err != nil {
		t.Fatal(err)
	}
	limits := storage.DefaultGoalLimits()
	created, err := db.CreateGoal(ctx, storage.Goal{
		SessionID: "ses_goal", Objective: "  修复目标存储  ", SuccessCriteria: "测试通过",
		Status: storage.GoalStatusActive, MaxTurns: limits.MaxTurns, MaxSeconds: limits.MaxSeconds, MaxTokens: limits.MaxTokens,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Objective != "修复目标存储" || created.Version != 1 || !created.CreatedAt.Equal(at) || !created.UpdatedAt.Equal(at) {
		t.Fatalf("created: %+v", created)
	}
	current, err := db.CurrentGoal(ctx, "ses_goal")
	if err != nil || current != created {
		t.Fatalf("current: %+v err %v want %+v", current, err, created)
	}

	at = at.Add(time.Minute)
	next := created
	next.Objective = "更新后的目标"
	next.SuccessCriteria = "全部测试通过"
	next.Status = storage.GoalStatusPaused
	next.PauseReason = "test_reason"
	next.MaxTurns, next.MaxSeconds, next.MaxTokens = 9, 900, 100_000
	next.TurnsUsed, next.SecondsUsed, next.TokensUsed = 2, 30, 4000
	next.BlockerStreak, next.LastBlocker, next.LastRunID, next.LastVerdict = 1, "blocked once", "run_1", "not_met"
	updated, err := db.UpdateGoal(ctx, next, created.Version)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != 2 || updated.Objective != next.Objective || updated.Status != storage.GoalStatusPaused || updated.PauseReason != "test_reason" ||
		updated.MaxTurns != 9 || updated.TurnsUsed != 2 || updated.LastBlocker != "blocked once" || !updated.UpdatedAt.Equal(at) || !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("updated: %+v", updated)
	}
	stale := updated
	stale.Objective = "stale write"
	if _, err := db.UpdateGoal(ctx, stale, created.Version); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("stale version: %v", err)
	}
	if _, err := db.UpdateGoal(ctx, updated, 0); !domain.IsCode(err, domain.CodeInvalidArgument) {
		t.Fatalf("missing version: %v", err)
	}
	missing := updated
	missing.ID = "goal_missing"
	if _, err := db.UpdateGoal(ctx, missing, updated.Version); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("missing goal: %v", err)
	}
}

func TestGoalOpenUniquenessTerminalFallbackAndRecreate(t *testing.T) {
	db := openTest(t)
	ctx := t.Context()
	first := createGoalFixture(t, db, "ses_unique", storage.GoalStatusActive)
	second := first
	second.ID = "goal_second"
	if _, err := db.CreateGoal(ctx, second); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("second open goal: %v", err)
	}
	terminal := first
	terminal.Status = storage.GoalStatusCleared
	cleared, err := db.UpdateGoal(ctx, terminal, first.Version)
	if err != nil || cleared.Status != storage.GoalStatusCleared {
		t.Fatalf("clear: %+v %v", cleared, err)
	}
	current, err := db.CurrentGoal(ctx, "ses_unique")
	if err != nil || current.ID != first.ID || current.Status != storage.GoalStatusCleared {
		t.Fatalf("terminal fallback: %+v %v", current, err)
	}
	second.ID = ""
	second.Objective = "replacement"
	replacement, err := db.CreateGoal(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	current, err = db.CurrentGoal(ctx, "ses_unique")
	if err != nil || current.ID != replacement.ID || current.Status != storage.GoalStatusActive {
		t.Fatalf("open goal should win over terminal fallback: %+v %v", current, err)
	}
}

func TestGoalMissingSessionAndCurrentNotFound(t *testing.T) {
	db := openTest(t)
	ctx := t.Context()
	limits := storage.DefaultGoalLimits()
	goal := storage.Goal{SessionID: "missing", Objective: "x", Status: storage.GoalStatusActive, MaxTurns: limits.MaxTurns, MaxSeconds: limits.MaxSeconds, MaxTokens: limits.MaxTokens}
	if _, err := db.CreateGoal(ctx, goal); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("missing session create: %v", err)
	}
	if err := db.CreateSession(ctx, storage.Session{ID: "empty"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CurrentGoal(ctx, "empty"); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("no goal: %v", err)
	}
	if _, err := db.CurrentGoal(ctx, "missing"); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("missing session current: %v", err)
	}
}

func TestPauseActiveGoalsOnlyTouchesActiveAndWaiting(t *testing.T) {
	db := openTest(t)
	ctx := t.Context()
	fixtures := map[storage.GoalStatus]storage.Goal{}
	for _, status := range []storage.GoalStatus{
		storage.GoalStatusActive, storage.GoalStatusWaiting, storage.GoalStatusPaused, storage.GoalStatusBlocked,
		storage.GoalStatusBudgetLimited, storage.GoalStatusComplete, storage.GoalStatusCleared,
	} {
		fixtures[status] = createGoalFixture(t, db, "ses_"+string(status), status)
	}
	pauseAt := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	count, err := db.PauseActiveGoals(ctx, storage.GoalPauseReasonServerRestart, pauseAt)
	if err != nil || count != 2 {
		t.Fatalf("pause count=%d err=%v", count, err)
	}
	for status, before := range fixtures {
		got, err := db.CurrentGoal(ctx, before.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		if status == storage.GoalStatusActive || status == storage.GoalStatusWaiting {
			if got.Status != storage.GoalStatusPaused || got.PauseReason != storage.GoalPauseReasonServerRestart || got.Version != before.Version+1 || !got.UpdatedAt.Equal(pauseAt) {
				t.Errorf("%s was not restart-paused correctly: %+v", status, got)
			}
			continue
		}
		if got.Status != status || got.Version != before.Version || got.PauseReason != before.PauseReason {
			t.Errorf("%s changed unexpectedly: %+v", status, got)
		}
	}
	if _, err := db.PauseActiveGoals(ctx, "", pauseAt); !domain.IsCode(err, domain.CodeInvalidArgument) {
		t.Fatalf("empty reason: %v", err)
	}
}

func TestGoalSessionDeleteCascades(t *testing.T) {
	db := openTest(t)
	ctx := t.Context()
	goal := createGoalFixture(t, db, "ses_cascade", storage.GoalStatusActive)
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM sessions WHERE id=?`, goal.SessionID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_goals WHERE id=?`, goal.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("cascade count=%d err=%v", count, err)
	}
}
