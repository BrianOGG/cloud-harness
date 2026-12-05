package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/migrations"
)

func createEventTestRun(t *testing.T, db *DB) string {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	if err := db.CreateSession(ctx, storage.Session{ID: "ses_events", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRun(ctx, storage.Run{ID: "run_events", SessionID: "ses_events", Status: domain.RunRunning, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return "run_events"
}

func TestEventClassificationRoundTripAndRetentionBoundary(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	runID := createEventTestRun(t, db)
	cutoff := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rows := []struct {
		id    string
		class security.Classification
		at    time.Time
	}{
		{"secret_old", security.ClassSecret, cutoff.Add(-time.Nanosecond)},
		{"secret_cutoff", security.ClassSecret, cutoff},
		{"secret_new", security.ClassSecret, cutoff.Add(time.Nanosecond)},
		{"sensitive_old", security.ClassSensitive, cutoff.Add(-time.Hour)},
		{"internal_old", security.ClassInternal, cutoff.Add(-time.Hour)},
	}
	for _, row := range rows {
		if _, err := db.AppendEvent(ctx, storage.Event{ID: row.id, RunID: runID, Type: "test", Payload: []byte(`{}`), Classification: row.class, CreatedAt: row.at, Persistent: true}); err != nil {
			t.Fatal(err)
		}
	}
	events, err := db.ListEvents(ctx, runID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != len(rows) {
		t.Fatalf("events = %d", len(events))
	}
	for _, ev := range events {
		if ev.Classification == "" {
			t.Fatalf("empty classification on %s", ev.ID)
		}
	}
	preview, err := db.PreviewPruneEventsByClassification(ctx, security.ClassSecret, cutoff)
	if err != nil || preview != 1 {
		t.Fatalf("preview = %d, %v", preview, err)
	}
	deleted, err := db.PruneEventsByClassification(ctx, security.ClassSecret, cutoff)
	if err != nil || deleted != 1 {
		t.Fatalf("deleted = %d, %v", deleted, err)
	}
	remaining, err := db.ListEvents(ctx, runID, 0)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, ev := range remaining {
		ids[ev.ID] = true
	}
	if ids["secret_old"] || !ids["secret_cutoff"] || !ids["secret_new"] || !ids["sensitive_old"] || !ids["internal_old"] {
		t.Fatalf("unexpected retention result: %#v", ids)
	}
	deleted, err = db.PruneEventsByClassification(ctx, security.ClassSensitive, time.Time{})
	if err != nil || deleted != 0 {
		t.Fatalf("zero cutoff deleted %d, %v", deleted, err)
	}
	if _, err := db.PruneEventsByClassification(ctx, security.Classification("unknown"), cutoff); err == nil {
		t.Fatal("invalid classification was accepted")
	}
	if _, err := db.sql.ExecContext(ctx, `INSERT INTO events(event_id, run_id, seq, type, payload_json, classification, created_at, persistent) VALUES('bad_class', ?, 99, 'test', '{}', 'unknown', ?, 1)`, runID, formatTime(cutoff)); err == nil {
		t.Fatal("database accepted an invalid classification")
	}
}

func TestMigration034DefaultsLegacyEventsToInternal(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, `CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	files, err := migrations.Files()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Version >= 34 {
			continue
		}
		if _, err := raw.ExecContext(ctx, file.SQL); err != nil {
			t.Fatalf("migration %d: %v", file.Version, err)
		}
		if _, err := raw.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`, file.Version, file.Name, formatTime(time.Now())); err != nil {
			t.Fatal(err)
		}
	}
	when := formatTime(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if _, err := raw.ExecContext(ctx, `INSERT INTO sessions(id, created_at, updated_at) VALUES('ses_legacy', ?, ?)`, when, when); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO runs(id, session_id, status, budget_json, version, created_at, updated_at) VALUES('run_legacy', 'ses_legacy', 'RUNNING', '{}', 1, ?, ?)`, when, when); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO events(event_id, run_id, seq, type, payload_json, created_at, persistent) VALUES('evt_legacy', 'run_legacy', 1, 'legacy', '{}', ?, 1)`, when); err != nil {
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
	version, err := db.SchemaVersion(ctx)
	if err != nil || version != 36 {
		t.Fatalf("schema version = %d, %v", version, err)
	}
	events, err := db.ListEvents(ctx, "run_legacy", 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("legacy events = %+v, %v", events, err)
	}
	if events[0].Classification != security.ClassInternal {
		t.Fatalf("legacy classification = %q", events[0].Classification)
	}
}
