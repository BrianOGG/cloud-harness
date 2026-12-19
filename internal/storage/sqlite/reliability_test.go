package sqlite

import (
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"testing"
	"time"
)

func TestConcurrentWritersAndChildRollback(t *testing.T) {
	ctx := t.Context()
	db := openTest(t)
	other, err := Open(ctx, db.path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	now := time.Now()
	if err := db.CreateSession(ctx, storage.Session{ID: "s", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	parent := storage.Run{ID: "parent", SessionID: "s", Status: domain.RunRunning, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.CreateRun(ctx, parent); err != nil {
		t.Fatal(err)
	}
	old, err := db.AcquireLease(ctx, parent.ID, "owner", now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ReleaseLease(ctx, parent.ID, old.OwnerID, old.LeaseVersion); err != nil {
		t.Fatal(err)
	}
	currentLease, err := other.AcquireLease(ctx, parent.ID, old.OwnerID, now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ReleaseLease(ctx, parent.ID, old.OwnerID, old.LeaseVersion); err != nil {
		t.Fatal(err)
	}
	if err := other.RequireLease(ctx, parent.ID, currentLease.OwnerID, currentLease.LeaseVersion, now); err != nil {
		t.Fatalf("stale release invalidated current lease: %v", err)
	}
	results := make(chan error, 2)
	for _, conn := range []*DB{db, other} {
		go func() {
			for range 20 {
				if err := conn.Charge(ctx, parent.ID, domain.ChargeModel, 1); err != nil {
					results <- err
					return
				}
			}
			results <- nil
		}()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	turn := storage.Turn{ID: "turn", SessionID: "s", Status: "completed", CreatedAt: now}
	child := parent
	child.ID, child.ParentRunID, child.TurnID = "child", parent.ID, turn.ID
	event := storage.Event{ID: "duplicate", RunID: child.ID, Type: "run.created", Persistent: true, CreatedAt: now}
	started := event
	started.RunID, started.Type = parent.ID, "child.started"
	if err := db.CreateChild(ctx, turn, child, event, started); err == nil {
		t.Fatal("duplicate event ID accepted")
	}
	current, err := db.GetRun(ctx, parent.ID)
	if err != nil || current.Budget.UsedModelCalls != 40 || current.Budget.UsedChildRuns != 0 {
		t.Fatalf("budget: %+v %v", current.Budget, err)
	}
	started.ID = "unique"
	if err := db.CreateChild(ctx, turn, child, event, started); err != nil {
		t.Fatalf("retry after rollback: %v", err)
	}
}

func TestRecoveryIsolatesMalformedRuns(t *testing.T) {
	db := openTest(t)
	ctx := t.Context()
	now := time.Now()
	if err := db.CreateSession(ctx, storage.Session{ID: "s", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"broken", "healthy"} {
		if err := db.CreateRun(ctx, storage.Run{ID: id, SessionID: "s", Status: domain.RunRunning, Version: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.sql.ExecContext(ctx, `UPDATE runs SET budget_json='[]' WHERE id='broken'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ListExpiredRunningRuns(ctx, now); err == nil {
		t.Fatal("explicit sweep lost corruption error")
	}
	runs, err := db.ListRecoveryCandidates(ctx, domain.RunRunning, now)
	if err != nil || len(runs) != 1 || runs[0].ID != "healthy" {
		t.Fatalf("recovery candidates %+v, err=%v", runs, err)
	}
}
