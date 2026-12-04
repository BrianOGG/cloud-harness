package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/migrations"
)

func TestMigration032UpgradesSummaryJobsAndEnforcesOneOpenCompaction(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, `CREATE TABLE schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	files, err := migrations.Files()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Version > 31 {
			continue
		}
		if _, err := raw.ExecContext(ctx, f.SQL); err != nil {
			t.Fatalf("migration %d: %v", f.Version, err)
		}
		if _, err := raw.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`, f.Version, f.Name, formatTime(time.Now())); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	if _, err := raw.ExecContext(ctx, `INSERT INTO summary_jobs
		(id, session_id, turn_id, run_id, status, attempts, last_error, created_at, updated_at)
		VALUES('sumjob_old', 'ses_old', 'trn_old', 'run_old', 'failed', 1, 'temporary', ?, ?)`, formatTime(now), formatTime(now)); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if version, err := db.SchemaVersion(ctx); err != nil || version != 35 {
		t.Fatalf("schema version = %d, error = %v", version, err)
	}
	old, err := db.GetSummaryJob(ctx, "sumjob_old")
	if err != nil {
		t.Fatal(err)
	}
	if old.Kind != storage.SummaryJobKindTurn || old.Result != "" || old.Status != storage.SummaryJobFailed || old.Attempts != 1 {
		t.Fatalf("legacy job changed unexpectedly: %+v", old)
	}

	compact := storage.SummaryJob{
		ID: "sumjob_compact", SessionID: "ses_old", TurnID: "trn_old", RunID: "run_old",
		Kind: storage.SummaryJobKindCompact, Status: storage.SummaryJobPending,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := db.SaveSummaryJob(ctx, compact); err != nil {
		t.Fatal(err)
	}
	duplicate := compact
	duplicate.ID = "sumjob_duplicate"
	if err := db.SaveSummaryJob(ctx, duplicate); err == nil {
		t.Fatal("a second open compaction was accepted")
	}
	compact.Status = storage.SummaryJobDone
	compact.Result = `{"confirmed_facts":[]}`
	compact.UpdatedAt = now.Add(time.Second)
	if err := db.UpdateSummaryJob(ctx, compact); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetSummaryJob(ctx, compact.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != storage.SummaryJobKindCompact || got.Status != storage.SummaryJobDone || got.Result != compact.Result {
		t.Fatalf("completed compaction = %+v", got)
	}
	if err := db.SaveSummaryJob(ctx, duplicate); err != nil {
		t.Fatalf("a new compaction after completion was rejected: %v", err)
	}
}
