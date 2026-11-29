package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func followUpRoot(t *testing.T, db *DB) storage.Run {
	t.Helper()
	ctx := t.Context()
	if err := db.CreateSession(ctx, storage.Session{ID: "session"}); err != nil {
		t.Fatal(err)
	}
	run := storage.Run{SessionID: "session", ID: "source", TurnID: "turn", Version: 1, Status: domain.RunRunning}
	if err := db.CreateTurn(ctx, storage.Turn{ID: "turn", SessionID: run.SessionID}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	return run
}

func TestFollowUpQueueRetryRaceAndRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "queue.db")
	open := func() *DB {
		db, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	first := open()
	other := open()
	root := followUpRoot(t, first)
	item := storage.FollowUp{SessionID: root.SessionID, RunID: root.ID, ID: "q1", Mode: "next", Content: "original"}
	row, err := first.SubmitFollowUp(ctx, item, "project", false)
	if err != nil {
		t.Fatal(err)
	}
	original := item
	item.Content = "different"
	if _, err := first.SubmitFollowUp(ctx, item, "project", false); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("key reuse: %v", err)
	}
	row.Content = "edited"
	row, err = other.ChangeFollowUp(ctx, row, false)
	if err != nil || row.Revision != 2 {
		t.Fatalf("edit: %+v %v", row, err)
	}
	retry, err := first.SubmitFollowUp(ctx, original, "project", false)
	if err != nil || retry != row {
		t.Fatalf("retried submission reset edit: %+v %v", retry, err)
	}
	old := row
	old.Revision = 1
	old.Content = "stale"
	if _, err := first.ChangeFollowUp(ctx, old, false); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("stale edit: %v", err)
	}
	for _, id := range []string{"q2", "q3"} {
		item.ID = id
		item.Content = id
		created, err := first.SubmitFollowUp(ctx, item, "project", false)
		if err != nil {
			t.Fatal(err)
		}
		if id == "q2" {
			if _, err := first.ChangeFollowUp(ctx, created, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	now := time.Now()
	for _, reason := range []domain.WaitReason{domain.WaitApproval, domain.WaitBudget, domain.WaitChild, domain.WaitUser, domain.WaitReconciliation} {
		root.Status, root.WaitReason = domain.RunWaiting, reason
		if err := first.CompareAndSwapRun(ctx, root, root.Version); err != nil {
			t.Fatal(err)
		}
		root.Version++
		claim, err := first.ClaimNextTurn(ctx, "project", false, now, now.Add(time.Minute))
		if err != nil || claim != nil {
			t.Fatalf("claimed during %s", reason)
		}
	}
	root.Status = domain.RunCompleted
	root.WaitReason = ""
	if err := first.CompareAndSwapRun(ctx, root, root.Version); err != nil {
		t.Fatal(err)
	}
	if wrong, err := first.ClaimNextTurn(ctx, "foreign", false, now, now.Add(time.Minute)); err != nil || wrong != nil {
		t.Fatalf("foreign scope: %+v %v", wrong, err)
	}
	ch := make(chan *storage.FollowUpClaim, 2)
	var wg sync.WaitGroup
	for _, db := range []*DB{first, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			claim, err := db.ClaimNextTurn(ctx, "project", false, now, now.Add(time.Minute))
			if err != nil {
				t.Errorf("claim: %v", err)
			}
			ch <- claim
		}()
	}
	wg.Wait()
	close(ch)
	var winner *storage.FollowUpClaim
	for c := range ch {
		if c != nil {
			if winner != nil {
				t.Fatal("two workers claimed one session")
			}
			winner = c
		}
	}
	if winner == nil || winner.ID != "q1" || winner.Content != "edited" {
		t.Fatalf("winner: %+v", winner)
	}
	if _, err := other.ChangeFollowUp(ctx, row, true); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("edit after claim: %v", err)
	}
	// A valid edit remains possible until the dispatch transaction commits.
	edited := winner.FollowUp
	edited.Content = "revised before dispatch"
	if _, err := other.ChangeFollowUp(ctx, edited, false); err != nil {
		t.Fatal(err)
	}
	winner, err = first.ClaimNextTurn(ctx, "project", false, now, now.Add(time.Minute))
	if err != nil || winner == nil || winner.Content != edited.Content {
		t.Fatalf("reclaim edit: %+v %v", winner, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := open()
	later := now.Add(2 * time.Minute)
	recovered, err := restarted.ClaimNextTurn(ctx, "project", false, later, later.Add(time.Minute))
	if err != nil || recovered == nil || recovered.ReservedRunID != winner.ReservedRunID || recovered.Token == winner.Token {
		t.Fatalf("lost claim: %+v %v", recovered, err)
	}
	newRun := storage.Run{ID: recovered.ReservedRunID, SessionID: root.SessionID, TurnID: "next", Status: domain.RunRunning, Version: 1}
	turn := storage.Turn{ID: "next", SessionID: root.SessionID, UserInput: recovered.Content}
	if err := other.CreateQueuedRun(ctx, *winner, turn, newRun); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("stale worker: %v", err)
	}
	bad := turn
	bad.ID = root.TurnID
	if err := restarted.CreateQueuedRun(ctx, *recovered, bad, newRun); err == nil {
		t.Fatal("expected duplicate turn rollback")
	}
	if err := other.SaveSessionPreferences(ctx, storage.SessionPreferences{SessionID: root.SessionID, ModelID: "default", ApprovalMode: "safe"}); err != nil {
		t.Fatal(err)
	}
	if err := restarted.CreateQueuedRun(ctx, *recovered, turn, newRun); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("dispatch raced preference change: %v", err)
	}
	if err := other.SaveSessionPreferences(ctx, storage.SessionPreferences{SessionID: root.SessionID, ModelID: "default", ApprovalMode: "ask"}); err != nil {
		t.Fatal(err)
	}
	if err := restarted.CreateQueuedRun(ctx, *recovered, turn, newRun); err != nil {
		t.Fatal(err)
	}
	if claim, err := restarted.ClaimNextTurn(ctx, "project", false, later, later.Add(time.Minute)); err != nil || claim != nil {
		t.Fatalf("parallel next turn: %+v %v", claim, err)
	}
	items, err := other.ListFollowUps(ctx, root.SessionID)
	if err != nil || len(items) != 3 || items[0].DispatchedRunID != newRun.ID || items[1].Status != "cancelled" {
		t.Fatalf("durable rows: %+v %v", items, err)
	}
}

func TestConsumeSteeringRequiresLeaseAndAtomicCheckpoint(t *testing.T) {
	ctx := t.Context()
	db := openTest(t)
	root := followUpRoot(t, db)
	item := storage.FollowUp{ID: "s", SessionID: root.SessionID, RunID: root.ID, Mode: "steer", Content: "correction"}
	if _, err := db.SubmitFollowUp(ctx, item, "", false); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	lease, err := db.AcquireLease(ctx, root.ID, "owner", now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	fail := errors.New("invalid snapshot")
	checked, err := db.NextSteering(ctx, root)
	if err != nil || checked == nil {
		t.Fatalf("read steering: %+v %v", checked, err)
	}
	callback := func() ([]byte, error) { return nil, fail }
	if used, err := db.ConsumeSteering(ctx, root, "wrong", lease.LeaseVersion, now, *checked, nil, callback); err != nil || used {
		t.Fatalf("stale lease: %t %v", used, err)
	}
	if used, err := db.ConsumeSteering(ctx, root, "owner", lease.LeaseVersion, now.Add(time.Minute), *checked, domain.E("hook_blocked", "rejected"), nil); err != nil || used {
		t.Fatalf("expired lease rejected a pending item: %t %v", used, err)
	}
	if _, err := db.ConsumeSteering(ctx, root, "owner", lease.LeaseVersion, now, *checked, nil, callback); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	rows, err := db.ListFollowUps(ctx, root.SessionID)
	if err != nil || len(rows) != 1 || rows[0].Status != "pending" {
		t.Fatalf("partial commit: %+v %v", rows, err)
	}
	root.Status = domain.RunCancelled
	if err := db.CompareAndSwapRun(context.Background(), root, root.Version); err != nil {
		t.Fatal(err)
	}
	rows, err = db.ListFollowUps(ctx, root.SessionID)
	if err != nil || rows[0].Status != "missed" {
		t.Fatalf("unconsumed was hidden: %+v %v", rows, err)
	}
}
