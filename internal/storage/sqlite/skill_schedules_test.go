package sqlite

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestScheduleClaimsAcrossConnectionsAndRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tasks.db")
	open := func() *DB {
		t.Helper()
		db, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	one, two := open(), open()
	now := time.Unix(1000, 0)
	schedule, err := one.CreateSchedule(ctx, "workspace", "review", "check", 2, now)
	if err != nil {
		t.Fatal(err)
	}
	due := now.Add(9 * time.Minute)
	if task, _, err := one.ClaimSchedule(ctx, "workspace/worktree", due); err != nil || task != nil {
		t.Fatalf("wrong scope: %v %v", task, err)
	}
	var wg sync.WaitGroup
	claimed := make(chan string, 2)
	for _, store := range []*DB{one, two} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			task, id, err := store.ClaimSchedule(ctx, "workspace", due)
			if err != nil {
				t.Error(err)
			} else if task != nil {
				claimed <- id
			}
		}()
	}
	wg.Wait()
	close(claimed)
	if len(claimed) != 1 {
		t.Fatalf("claims = %d", len(claimed))
	}
	id := <-claimed
	// Crash before an acknowledgement. Reopening both handles must not issue
	// the same slot again, even when several intervals elapsed offline.
	_ = one.Close()
	_ = two.Close()
	db := open()
	defer func() { _ = db.Close() }()
	if task, _, err := db.ClaimSchedule(ctx, "workspace", due); err != nil || task != nil {
		t.Fatalf("replayed claim: %+v %v", task, err)
	}
	list, err := db.ListSchedules(ctx, "workspace")
	if err != nil || len(list) != 1 || list[0].NextAt != now.Add(10*time.Minute).UnixMilli() || list[0].LastAt != due.UnixMilli() {
		t.Fatalf("schedule %+v %v", list, err)
	}
	inbox, err := db.ListOccurrences(ctx, "workspace")
	if err != nil || len(inbox) != 1 || inbox[0].Status != "RESERVED" || inbox[0].RunID != "" {
		t.Fatalf("ambiguous start: %+v %v", inbox, err)
	}
	if task, _, err := db.ClaimSchedule(ctx, "workspace", due.Add(time.Hour)); err != nil || task != nil {
		t.Fatalf("uncertain pre-run claim admitted overlap: %+v %v", task, err)
	}
	// A recorded run is its own acknowledgement. Waiting blocks subsequent
	// slots, independent of the manager process that created the run.
	run := storage.Run{ID: id, SessionID: schedule.SessionID, Status: domain.RunWaiting, Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	later := due.Add(time.Hour)
	if task, _, err := db.ClaimSchedule(ctx, "workspace", later); err != nil || task != nil {
		t.Fatalf("overlap: %+v %v", task, err)
	}
	inbox, err = db.ListOccurrences(ctx, "workspace")
	if err != nil || len(inbox) != 1 || inbox[0].RunID != id || inbox[0].Status != "WAITING" {
		t.Fatalf("missing link: %+v %v", inbox, err)
	}
	if _, err = db.sql.ExecContext(ctx, "DELETE FROM runs WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	if inbox, err = db.ListOccurrences(ctx, "workspace"); err != nil || len(inbox) != 0 {
		t.Fatalf("retained results: %+v %v", inbox, err)
	}
	if err = db.SetSchedulePaused(ctx, "workspace", schedule.ID, true, later); err != nil {
		t.Fatal(err)
	}
	if task, _, err := db.ClaimSchedule(ctx, "workspace", later); err != nil || task != nil {
		t.Fatalf("paused: %+v %v", task, err)
	}
	if err = db.SetSchedulePaused(ctx, "workspace", schedule.ID, false, later); err != nil {
		t.Fatal(err)
	}
	if err = db.SetSchedulePaused(ctx, "workspace", schedule.ID, false, later.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	task, _, err := db.ClaimSchedule(ctx, "workspace", later.Add(2*time.Minute))
	if err != nil || task == nil {
		t.Fatalf("resume: %+v %v", task, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err = db.ClaimSchedule(cancelled, "workspace", later.Add(time.Hour)); err == nil {
		t.Fatal("cancelled claim succeeded")
	}
}

func TestPublicationReservationRequiresManualRecoveryAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.db")
	open := func() *DB {
		db, err := Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	ctx := t.Context()
	w, err := db.ImportGitHubWork(ctx, "scope", "team/repo", 7)
	if err != nil {
		t.Fatal(err)
	}
	w, err = db.ClaimGitHubWork(ctx, "scope", w.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	run := storage.Run{ID: w.RunID, SessionID: w.SessionID, Status: domain.RunCompleted, Version: 1}
	if err = db.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	db.now = func() time.Time { return now }
	if err = db.ClaimPublication(ctx, "scope", w.ID); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	db = open()
	defer func() { _ = db.Close() }()
	db.now = func() time.Time { return now }
	if err = db.ClaimPublication(ctx, "scope", w.ID); err == nil {
		t.Fatal("uncertain publish retried")
	}
	if err = db.LinkWorkPR(ctx, "scope", w.ID, 14, 0); err == nil {
		t.Fatal("in-flight publish overwritten")
	}
	now = now.Add(time.Hour)
	if err = db.LinkWorkPR(ctx, "elsewhere", w.ID, 14, 0); err == nil {
		t.Fatal("cross-workspace association")
	}
	if err = db.LinkWorkPR(ctx, "scope", w.ID, 14, 0); err != nil {
		t.Fatal(err)
	}
	if err = db.LinkWorkPR(ctx, "scope", w.ID, 15, 0); err == nil {
		t.Fatal("stale manual overwrite")
	}
	if err = db.LinkWorkPR(ctx, "scope", w.ID, 15, 14); err != nil {
		t.Fatal(err)
	}
	w, err = db.GetGitHubWork(ctx, "scope", w.ID)
	if err != nil || w.PR != 15 || w.Publishing || w.RunStatus != "COMPLETED" {
		t.Fatalf("association %+v %v", w, err)
	}
}
