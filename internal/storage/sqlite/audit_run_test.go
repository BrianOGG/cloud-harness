package sqlite

import (
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestInitialRunLeaseAndCreationRollback(t *testing.T) {
	ctx, db, now := t.Context(), openTest(t), time.Now()
	if err := db.CreateSession(ctx, storage.Session{ID: "s", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	turn := storage.Turn{ID: "turn", SessionID: "s", Status: "completed", UserInput: "synthetic input", CreatedAt: now}
	run := storage.Run{ID: "run", TurnID: turn.ID, SessionID: "s", Status: domain.RunRunning, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}
	ev := storage.Event{ID: "created", RunID: run.ID, Type: "run.created", Persistent: true, Payload: []byte("{}"), CreatedAt: now}
	lease := storage.Lease{RunID: run.ID, OwnerID: "local", LeaseVersion: 1, HeartbeatAt: now, ExpiresAt: now.Add(time.Second)}
	initial := storage.WithInitialRunLease(ctx, lease)
	// Introduce a regular write failure after the turn is inserted.
	if err := db.CreateTurnAndRunWithImages(initial, turn, run, nil, map[string][]byte{"test": nil}, ev); err == nil {
		t.Fatal("NULL image should fail creation")
	}
	messages, err := db.ListMessages(ctx, "s", nil, 10)
	if err != nil || len(messages.Messages) != 0 {
		t.Fatalf("failed creation left a user message: %+v %v", messages, err)
	}
	if err := db.CreateTurnAndRunWithImages(initial, turn, run, nil, nil, ev); err != nil {
		t.Fatal(err)
	}
	runs, err := db.ListRecoveryCandidates(ctx, domain.RunRunning, now)
	if err != nil || len(runs) != 0 {
		t.Fatalf("live startup visible to recovery: %+v %v", runs, err)
	}
	if _, err := db.AcquireLease(ctx, run.ID, lease.OwnerID, now, now.Add(time.Minute)); !domain.IsCode(err, domain.CodeLease) {
		t.Fatalf("same-owner duplicate result: %v", err)
	}
	later := now.Add(2 * time.Second)
	runs, err = db.ListRecoveryCandidates(ctx, domain.RunRunning, later)
	if err != nil || len(runs) != 1 || runs[0].ID != run.ID {
		t.Fatalf("expired startup was not recovered: %+v %v", runs, err)
	}
	winner, err := db.AcquireLease(ctx, run.ID, lease.OwnerID, later, later.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	run.Status = domain.RunFailed
	run.UpdatedAt = later
	terminal := storage.Event{ID: "terminal", Type: "run.FAILED", Persistent: true, Payload: []byte("{}"), CreatedAt: later}
	old := storage.WithExecutionLease(ctx, lease, func() time.Time { return later })
	if err := db.CommitRunTransition(old, run, run.Version, terminal); !domain.IsCode(err, domain.CodeLease) {
		t.Fatalf("stale generation transition: %v", err)
	}
	current := storage.WithExecutionLease(ctx, winner, func() time.Time { return later })
	if err := db.CommitRunTransition(current, run, run.Version, terminal); err != nil {
		t.Fatal(err)
	}
}

func TestRunTransitionDoesNotOverwriteUsageChargedAfterRead(t *testing.T) {
	for _, status := range []domain.RunStatus{domain.RunCompleted, domain.RunCancelled} {
		t.Run(string(status), func(t *testing.T) {
			ctx, db, now := t.Context(), openTest(t), time.Now()
			if err := db.CreateSession(ctx, storage.Session{ID: "s", CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			root := storage.Run{ID: "root", SessionID: "s", Status: domain.RunRunning, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}
			if err := db.CreateRun(ctx, root); err != nil {
				t.Fatal(err)
			}
			child := storage.Run{ID: "child", ParentRunID: root.ID, SessionID: "s", Status: domain.RunRunning, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}
			if err := db.CreateRun(ctx, child); err != nil {
				t.Fatal(err)
			}
			stale, err := db.GetRun(ctx, root.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.ChargeUsage(ctx, child.ID, domain.UsageCharge{InputTokens: 25, OutputTokens: 6}); err != nil {
				t.Fatal(err)
			}
			stale.Status = status
			ev := storage.Event{ID: "terminal", Type: "run.transition", Persistent: true, Payload: []byte("{}"), CreatedAt: now}
			if err := db.CommitRunTransition(ctx, stale, stale.Version, ev); err != nil {
				t.Fatal(err)
			}
			result, err := db.GetRun(ctx, root.ID)
			if err != nil || result.Budget.UsedTokens() != 31 {
				t.Fatalf("usage=%+v err=%v", result.Budget, err)
			}
			if status == domain.RunCompleted && (!result.Budget.Reply.Captured || result.Budget.Reply.Input != 25) {
				t.Fatalf("reply usage came from stale snapshot: %+v", result.Budget.Reply)
			}
		})
	}
}
