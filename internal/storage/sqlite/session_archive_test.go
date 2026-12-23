package sqlite

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestArchiveSessionInvalidatesClaimedFollowUp(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "archive-queue.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	if err := db.CreateSession(ctx, storage.Session{ID: "s", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	previous := storage.Run{ID: "r", SessionID: "s", Status: domain.RunRunning,
		Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.CreateRun(ctx, previous); err != nil {
		t.Fatal(err)
	}
	input := storage.FollowUp{ID: "f", SessionID: "s", RunID: "r", Mode: "next", Content: "next"}
	if _, err := db.SubmitFollowUp(ctx, input, "", false); err != nil {
		t.Fatal(err)
	}
	previous.Status = domain.RunCompleted
	if err := db.CompareAndSwapRun(ctx, previous, previous.Version); err != nil {
		t.Fatal(err)
	}
	claim, err := db.ClaimNextTurn(ctx, "", false, now, now.Add(time.Minute))
	if err != nil || claim == nil {
		t.Fatalf("queue claim: %+v %v", claim, err)
	}
	if _, err := db.ArchiveSessionIfIdle(ctx, "s", false); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("guarded archive accepted the queued item: %v", err)
	}
	at, err := db.ArchiveSessionIfIdle(ctx, "s", true)
	if err != nil || at.IsZero() {
		t.Fatalf("confirmed archive: %v %v", at, err)
	}
	next := storage.Run{ID: claim.ReservedRunID, SessionID: "s", Status: domain.RunRunning}
	turn := storage.Turn{ID: "t", SessionID: "s", UserInput: claim.Content}
	if err := db.CreateQueuedRun(ctx, *claim, turn, next); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("stale queue claim launched after archive: %v", err)
	}
	items, err := db.ListFollowUps(ctx, "s")
	if err != nil || len(items) != 1 || items[0].Status != "cancelled" {
		t.Fatalf("queue was not cancelled: %+v %v", items, err)
	}
}
