package agent

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

type failingPauseGoalStore struct {
	storage.Store
	err error
}

func (s failingPauseGoalStore) PauseActiveGoals(context.Context, string, time.Time) (int, error) {
	return 0, s.err
}

func TestPauseGoalsOnStart(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "goals.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	limits := storage.DefaultGoalLimits()
	create := func(id string, status storage.GoalStatus) storage.Goal {
		t.Helper()
		if err := db.CreateSession(ctx, storage.Session{ID: id}); err != nil {
			t.Fatal(err)
		}
		goal, err := db.CreateGoal(ctx, storage.Goal{
			SessionID: id, Objective: "finish " + id, Status: status,
			MaxTurns: limits.MaxTurns, MaxSeconds: limits.MaxSeconds, MaxTokens: limits.MaxTokens,
		})
		if err != nil {
			t.Fatal(err)
		}
		return goal
	}
	active := create("ses_active", storage.GoalStatusActive)
	waiting := create("ses_waiting", storage.GoalStatusWaiting)
	paused := create("ses_paused", storage.GoalStatusPaused)
	startedAt := time.Date(2026, 11, 30, 13, 0, 0, 0, time.UTC)
	m := &Manager{Store: db, Now: func() time.Time { return startedAt }}
	count, err := m.PauseGoalsOnStart(ctx)
	if err != nil || count != 2 {
		t.Fatalf("PauseGoalsOnStart count=%d err=%v", count, err)
	}
	for _, before := range []storage.Goal{active, waiting} {
		got, err := db.CurrentGoal(ctx, before.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != storage.GoalStatusPaused || got.PauseReason != storage.GoalPauseReasonServerRestart || got.Version != before.Version+1 || !got.UpdatedAt.Equal(startedAt) {
			t.Errorf("restart pause: %+v", got)
		}
	}
	got, err := db.CurrentGoal(ctx, paused.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != paused.Version || got.PauseReason != "" {
		t.Fatalf("already paused goal changed: %+v", got)
	}
	var nilStore *Manager
	if count, err := nilStore.PauseGoalsOnStart(ctx); err != nil || count != 0 {
		t.Fatalf("nil manager count=%d err=%v", count, err)
	}
	wantErr := errors.New("pause store failed")
	failing := &Manager{Store: failingPauseGoalStore{Store: db, err: wantErr}}
	if count, err := failing.PauseGoalsOnStart(ctx); !errors.Is(err, wantErr) || count != 0 {
		t.Fatalf("failure propagation count=%d err=%v", count, err)
	}
}
