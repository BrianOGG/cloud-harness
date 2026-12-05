package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

type pendingSummaryWaitStore struct{ storage.Store }

func (pendingSummaryWaitStore) GetSummaryJob(_ context.Context, id string) (storage.SummaryJob, error) {
	return storage.SummaryJob{ID: id, Status: storage.SummaryJobPending}, nil
}

func (pendingSummaryWaitStore) GetMemoryJob(_ context.Context, id string) (storage.MemoryJob, error) {
	return storage.MemoryJob{ID: id, Status: storage.MemoryJobPending}, nil
}

func TestHistoryJobWaitWakeupAndCancellation(t *testing.T) {
	m := &Manager{Store: pendingSummaryWaitStore{}}
	first := m.summaryJobWaitChannel()
	second := m.summaryJobWaitChannel()
	if first != second {
		t.Fatal("waiters did not share a notification generation")
	}
	m.notifySummaryJob()
	select {
	case <-first:
	default:
		t.Fatal("job notification did not wake waiters")
	}
	select {
	case <-second:
	default:
		t.Fatal("job notification did not broadcast to all waiters")
	}
	if next := m.summaryJobWaitChannel(); next == first {
		t.Fatal("notification did not advance the waiter generation")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.WaitCompaction(ctx, "summary"); !errors.Is(err, context.Canceled) {
		t.Fatalf("WaitCompaction cancellation = %v", err)
	}
	if _, err := m.WaitMemoryJob(ctx, "memory"); !errors.Is(err, context.Canceled) {
		t.Fatalf("WaitMemoryJob cancellation = %v", err)
	}
}

func TestHistoryRecentSessionTurnsAreBounded(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	m := &Manager{Store: db}
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	if err := db.CreateSession(ctx, storage.Session{ID: "ses", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		turnID := fmt.Sprintf("turn_%02d", i)
		at := now.Add(time.Duration(i) * time.Minute)
		if err := db.CreateTurn(ctx, storage.Turn{ID: turnID, SessionID: "ses", UserInput: "user", Status: "open", CreatedAt: at}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateRun(ctx, storage.Run{ID: "run_" + turnID, SessionID: "ses", TurnID: turnID, Status: domain.RunCompleted, FinalAnswer: "answer " + turnID, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: at, UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
		if err := db.IndexHistory(ctx, storage.HistoryDoc{SourceID: turnID, SessionID: "ses", RawText: "user " + turnID, CreatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	turns := m.recentSessionTurns(ctx, "ses", "turn_09", historyTurns)
	if len(turns) != historyTurns {
		t.Fatalf("got %d turns, want %d", len(turns), historyTurns)
	}
	if turns[0].TurnID != "turn_03" || turns[len(turns)-1].TurnID != "turn_08" {
		t.Fatalf("bounded chronological window = %+v", turns)
	}
	for _, turn := range turns {
		if turn.Answer != "answer "+turn.TurnID {
			t.Fatalf("lost answer for %s: %+v", turn.TurnID, turn)
		}
	}
}
