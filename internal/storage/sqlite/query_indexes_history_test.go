package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestMigration036IndexesUpgradeAndReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "indexes.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a v35 database: the new indexes are absent and the redundant
	// indexes have been restored.
	if _, err := db.sql.ExecContext(ctx, `
		DELETE FROM schema_migrations WHERE version = 36;
		DROP INDEX idx_events_run_type_seq;
		DROP INDEX idx_runs_status_created;
		CREATE INDEX idx_events_run ON events(run_id, seq);
		CREATE INDEX idx_history_exact_term ON history_exact(term);
	`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("no-op migration on query-only store: %v", err)
	}
	if _, err := db.sql.ExecContext(ctx, "PRAGMA query_only = OFF"); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"idx_scoped_grants_session_run": true, "idx_model_responses_run_created": true,
		"idx_tool_batches_run": true, "idx_approvals_run": true,
		"idx_turns_session_created": true, "idx_runs_status_created": true,
		"idx_events_run_type_seq": true, "idx_checkpoints_run_version": true,
		"idx_history_exact_source": true,
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'index'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		got[name] = true
	}
	for name := range want {
		if !got[name] {
			t.Errorf("missing index %s", name)
		}
	}
	for _, name := range []string{"idx_events_run", "idx_history_exact_term"} {
		if got[name] {
			t.Errorf("redundant index %s still exists", name)
		}
	}
}

func TestAppendEventConcurrentHandlesAllocateUniqueSequences(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "events.db")
	first, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	now := time.Now()
	if err := first.CreateSession(ctx, storage.Session{ID: "ses", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := first.CreateRun(ctx, storage.Run{ID: "run", SessionID: "ses", Status: domain.RunRunning, Version: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	second, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Close() }()
	const writers, each = 2, 20
	seqs := make(chan int64, writers*each)
	errs := make(chan error, writers*each)
	var wg sync.WaitGroup
	for writer := 0; writer < writers; writer++ {
		db := first
		if writer%2 == 1 {
			db = second
		}
		wg.Add(1)
		go func(db *DB) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				seq, err := db.AppendEvent(ctx, storage.Event{RunID: "run", Type: "concurrent", Payload: json.RawMessage(`{}`), Persistent: true, CreatedAt: now})
				if err != nil {
					errs <- err
					continue
				}
				seqs <- seq
			}
		}(db)
	}
	wg.Wait()
	close(seqs)
	close(errs)
	for err := range errs {
		t.Errorf("AppendEvent: %v", err)
	}
	seen := map[int64]bool{}
	for seq := range seqs {
		if seen[seq] {
			t.Errorf("duplicate sequence %d", seq)
		}
		seen[seq] = true
	}
	if len(seen) != writers*each {
		t.Fatalf("got %d sequences, want %d", len(seen), writers*each)
	}
}

func TestRunProjectionAndRecentTurns(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	if err := db.CreateSession(ctx, storage.Session{ID: "ses", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for i, turn := range []string{"old", "middle", "new", "excluded", "blank"} {
		at := now.Add(time.Duration(i) * time.Minute)
		runID := "run_" + turn
		if _, err := db.sql.ExecContext(ctx, `INSERT INTO runs(id, session_id, turn_id, status, budget_json, version, created_at, updated_at) VALUES(?, 'ses', ?, 'COMPLETED', '{}', 1, ?, ?)`, runID, turn, formatTime(at), formatTime(at)); err != nil {
			t.Fatal(err)
		}
		raw := "user " + turn
		if turn == "blank" {
			raw = "  "
		}
		if _, err := db.sql.ExecContext(ctx, `INSERT INTO history_docs(source_id, session_id, raw_text, metadata_json, created_at) VALUES(?, 'ses', ?, '{}', ?)`, turn, raw, formatTime(at)); err != nil {
			t.Fatal(err)
		}
		if turn == "middle" {
			if _, err := db.sql.ExecContext(ctx, `INSERT INTO history_docs(source_id, session_id, raw_text, metadata_json, created_at) VALUES('ans_middle', 'ses', 'fallback answer', '{}', ?)`, formatTime(at)); err != nil {
				t.Fatal(err)
			}
		}
		if turn == "new" {
			if err := db.SaveCheckpoint(ctx, runID, 1, []byte(`{"approval_mode":"safe","reasoning_effort":"high","policy":{"workspace":"/old"},"messages":[{"text":"large"}]}`), at); err != nil {
				t.Fatal(err)
			}
			if err := db.SaveCheckpoint(ctx, runID, 2, []byte(`{"approval_mode":"full-auto","reasoning_effort":"low","policy":{"workspace":"/latest"}}`), at.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			if err := db.SaveCheckpoint(ctx, runID, 3, []byte(`{"approval_mode":`), at.Add(2*time.Second)); err != nil {
				t.Fatal(err)
			}
		}
	}
	// A child run must not become a separate conversation turn.
	if _, err := db.sql.ExecContext(ctx, `INSERT INTO runs(id, parent_run_id, session_id, turn_id, status, budget_json, version, created_at, updated_at) VALUES('child', 'run_new', 'ses', 'child_turn', 'COMPLETED', '{}', 1, ?, ?)`, formatTime(now.Add(10*time.Minute)), formatTime(now.Add(10*time.Minute))); err != nil {
		t.Fatal(err)
	}
	turns, err := db.RecentSessionTurns(ctx, "ses", "excluded", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 || turns[0].TurnID != "new" || turns[1].TurnID != "middle" {
		t.Fatalf("recent turns = %+v", turns)
	}
	if turns[1].Answer != "fallback answer" {
		t.Fatalf("answer fallback = %q", turns[1].Answer)
	}
	choices, err := db.RunPublicChoices(ctx, "run_new")
	if err != nil {
		t.Fatal(err)
	}
	if choices.ApprovalMode != "" || choices.Workspace != "" {
		t.Fatalf("malformed latest checkpoint invented choices: %+v", choices)
	}
	batch, err := db.RunPublicChoicesBatch(ctx, []string{"run_new", "run_old"})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch) != 2 {
		t.Fatalf("batch projection = %+v", batch)
	}
	for _, eventType := range []string{"noise", "model.fallback", "noise"} {
		if _, err := db.AppendEvent(ctx, storage.Event{RunID: "run_new", Type: eventType, Persistent: true, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	events, err := db.EventsByType(ctx, "run_new", "model.fallback")
	if err != nil || len(events) != 1 || events[0].Seq != 2 {
		t.Fatalf("typed events = %+v err=%v", events, err)
	}
}

func BenchmarkHistorySearchByScope(b *testing.B) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(b.TempDir(), "benchmark.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := time.Now()
	for i := 0; i < 500; i++ {
		if err := db.IndexHistory(ctx, storage.HistoryDoc{SourceID: fmt.Sprintf("bench_%03d", i), SessionID: "ses", RawText: "deployment alpha_token configuration", CreatedAt: now.Add(time.Duration(i) * time.Second)}); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits, err := db.SearchHistoryByScope(ctx, "session", "ses", "", "alpha_token", 20)
		if err != nil || len(hits) != 20 {
			b.Fatalf("hits=%d err=%v", len(hits), err)
		}
	}
}

func TestHistorySearchFillsLimitAcrossExactAndFTSTiers(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	now := time.Now()
	for _, doc := range []storage.HistoryDoc{
		{SourceID: "exact", SessionID: "ses", RawText: "parseToolCallID failure", CreatedAt: now.Add(2 * time.Second)},
		{SourceID: "fts_new", SessionID: "ses", RawText: "ParseToolCallID failure", CreatedAt: now.Add(time.Second)},
		{SourceID: "fts_old", SessionID: "ses", RawText: "ParseToolCallID failure", CreatedAt: now},
	} {
		if err := db.IndexHistory(ctx, doc); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := db.SearchHistory(ctx, "ses", "parseToolCallID failure", 2)
	if err != nil || len(hits) != 2 {
		t.Fatalf("cross-tier search returned %d hits, err=%v", len(hits), err)
	}
	if hits[0].SourceID != "exact" || hits[0].MatchKind != "exact" || hits[1].SourceID != "fts_new" || hits[1].MatchKind != "fts" {
		t.Fatalf("cross-tier ordering = %+v", hits)
	}
}

func TestHistorySearchLimitAndIndexBatching(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	now := time.Now()
	for i := 0; i < maxHistorySearchLimit+25; i++ {
		doc := storage.HistoryDoc{SourceID: fmt.Sprintf("doc_%03d", i), SessionID: "ses", RawText: "alpha_token deployment", CreatedAt: now.Add(time.Duration(i) * time.Second)}
		if err := db.IndexHistory(ctx, doc); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := db.SearchHistory(ctx, "ses", "alpha_token", 10000)
	if err != nil || len(hits) != maxHistorySearchLimit {
		t.Fatalf("bounded search returned %d hits, err=%v", len(hits), err)
	}
	// Exercise more than one multi-row INSERT while keeping the raw document.
	raw := ""
	for i := 0; i < historyInsertBatch+20; i++ {
		raw += fmt.Sprintf("file_%04d.go ", i)
	}
	if err := db.IndexHistory(ctx, storage.HistoryDoc{SourceID: "large", SessionID: "ses", RawText: raw, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM history_exact WHERE source_id = 'large'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count < historyInsertBatch {
		t.Fatalf("batched exact rows = %d", count)
	}
}
