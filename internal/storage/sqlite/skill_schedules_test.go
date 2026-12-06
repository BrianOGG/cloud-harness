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
	schedule, err := one.CreateSchedule(ctx, "workspace", storage.ScheduleSpec{Skill: "review", Prompt: "check", Minutes: 2}, now)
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

func TestCronScheduleSlotsPauseEditAndRunNow(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "cron.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	at := func(value string) time.Time {
		t.Helper()
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	next := func(want string) storage.SkillSchedule {
		t.Helper()
		list, err := db.ListSchedules(ctx, "workspace")
		if err != nil || len(list) != 1 || list[0].NextAt != at(want).UnixMilli() {
			t.Fatalf("next slot: %+v %v, want %s", list, err, want)
		}
		return list[0]
	}
	// 09:00 in Shanghai is 01:00 UTC.
	spec := storage.ScheduleSpec{Skill: "review", Prompt: "check", Cron: "0 9 * * *", Timezone: "Asia/Shanghai"}
	created, err := db.CreateSchedule(ctx, "workspace", spec, at("2026-03-07T00:00:00Z"))
	if err != nil || created.Minutes != 0 || created.Cron != spec.Cron {
		t.Fatalf("create: %+v %v", created, err)
	}
	if row := next("2026-03-07T01:00:00Z"); row.Minutes != 0 || row.Timezone != "Asia/Shanghai" {
		t.Fatalf("stored: %+v", row)
	}
	if task, _, err := db.ClaimSchedule(ctx, "workspace", at("2026-03-07T00:59:59Z")); err != nil || task != nil {
		t.Fatalf("early claim: %+v %v", task, err)
	}
	// Three days offline coalesce into one run and the next future slot.
	task, runID, err := db.ClaimSchedule(ctx, "workspace", at("2026-03-10T05:00:00Z"))
	if err != nil || task == nil || task.NextAt != at("2026-03-11T01:00:00Z").UnixMilli() {
		t.Fatalf("claim: %+v %v", task, err)
	}
	next("2026-03-11T01:00:00Z")
	if err = db.SetOccurrenceState(ctx, runID, "START_FAILED"); err != nil {
		t.Fatal(err)
	}

	// Run now adds an occurrence, keeps the regular slot and refuses overlap.
	manual, manualID, err := db.RunScheduleNow(ctx, "workspace", created.ID, at("2026-03-10T06:00:00Z"))
	if err != nil || manual == nil || manualID == "" {
		t.Fatalf("run now: %+v %v", manual, err)
	}
	next("2026-03-11T01:00:00Z")
	if _, _, err = db.RunScheduleNow(ctx, "workspace", created.ID, at("2026-03-10T06:00:01Z")); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("overlapping run now: %v", err)
	}
	if _, _, err = db.RunScheduleNow(ctx, "other", created.ID, at("2026-03-10T06:00:01Z")); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("foreign scope: %v", err)
	}
	if err = db.SetOccurrenceState(ctx, manualID, "START_FAILED"); err != nil {
		t.Fatal(err)
	}
	if inbox, err := db.ListOccurrences(ctx, "workspace"); err != nil || len(inbox) != 2 {
		t.Fatalf("inbox: %+v %v", inbox, err)
	}

	// A manual run on the slot's exact millisecond must not block that slot.
	if _, manualID, err = db.RunScheduleNow(ctx, "workspace", created.ID, at("2026-03-11T01:00:00Z")); err != nil {
		t.Fatalf("run now on slot: %v", err)
	}
	if err = db.SetOccurrenceState(ctx, manualID, "START_FAILED"); err != nil {
		t.Fatal(err)
	}
	if task, runID, err = db.ClaimSchedule(ctx, "workspace", at("2026-03-11T01:00:00Z")); err != nil || task == nil {
		t.Fatalf("claim after manual run on slot: %+v %v", task, err)
	}
	if err = db.SetOccurrenceState(ctx, runID, "START_FAILED"); err != nil {
		t.Fatal(err)
	}

	// Resuming aims at the next slot after the resume instant; resuming a
	// running schedule again leaves it alone.
	if err = db.SetSchedulePaused(ctx, "workspace", created.ID, true, at("2026-03-10T07:00:00Z")); err != nil {
		t.Fatal(err)
	}
	if err = db.SetSchedulePaused(ctx, "workspace", created.ID, false, at("2026-03-12T02:00:00Z")); err != nil {
		t.Fatal(err)
	}
	next("2026-03-13T01:00:00Z")
	if err = db.SetSchedulePaused(ctx, "workspace", created.ID, false, at("2026-03-14T02:00:00Z")); err != nil {
		t.Fatal(err)
	}
	next("2026-03-13T01:00:00Z")

	// An unchanged trigger keeps its slot; a new zone or interval restarts it.
	spec.Prompt = "check again"
	if err = db.UpdateSchedule(ctx, "workspace", created.ID, spec, at("2026-03-12T03:00:00Z")); err != nil {
		t.Fatal(err)
	}
	next("2026-03-13T01:00:00Z")
	spec.Timezone = "UTC"
	if err = db.UpdateSchedule(ctx, "workspace", created.ID, spec, at("2026-03-12T03:00:00Z")); err != nil {
		t.Fatal(err)
	}
	next("2026-03-12T09:00:00Z")
	if err = db.UpdateSchedule(ctx, "workspace", created.ID, storage.ScheduleSpec{Skill: "review", Prompt: "check", Minutes: 30}, at("2026-03-12T03:00:00Z")); err != nil {
		t.Fatal(err)
	}
	if row := next("2026-03-12T03:30:00Z"); row.Minutes != 30 || row.Cron != "" || row.Timezone != "" {
		t.Fatalf("interval: %+v", row)
	}
	if err = db.UpdateSchedule(ctx, "workspace", "sched_missing", spec, at("2026-03-12T03:00:00Z")); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("missing schedule: %v", err)
	}
}
