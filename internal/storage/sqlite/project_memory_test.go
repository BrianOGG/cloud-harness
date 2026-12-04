package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/migrations"
)

func TestMigration031PreservesLegacyProjectMemories(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	files, err := migrations.Files()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Version >= 31 {
			continue
		}
		if _, err := raw.ExecContext(ctx, f.SQL); err != nil {
			t.Fatalf("migration %d: %v", f.Version, err)
		}
		if _, err := raw.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`, f.Version, f.Name, formatTime(time.Now())); err != nil {
			t.Fatal(err)
		}
	}
	// Seed a legacy v015/v030 project_memories row.
	if _, err := raw.ExecContext(ctx, `
		INSERT INTO project_memories(id, project_id, kind, content, source_session_id, source_run_id, updated_at)
		VALUES('mem_legacy', 'proj_a', 'decision', 'use sqlite WAL', 'ses_old', 'run_old', '2026-12-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	items, err := db.ListScopedMemories(ctx, "all", "proj_a", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 migrated memory, got %+v", items)
	}
	got := items[0]
	if got.ID != "mem_legacy" || got.Scope != storage.MemoryScopeProject || got.ProjectID != "proj_a" ||
		got.Kind != storage.MemoryKindDecision || got.Origin != storage.MemoryOriginManual || got.Pinned || got.HitCount != 0 {
		t.Fatalf("unexpected migrated row: %+v", got)
	}
}

func TestScopedMemoryCRUDDedupePromotionAndIsolation(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)

	// Save a global memory (no project required) and a project memory.
	g1, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{
		Scope:   storage.MemoryScopeGlobal,
		Kind:    storage.MemoryKindConstraint,
		Content: "回复始终保持中文简洁风格",
		Origin:  storage.MemoryOriginAuto,
		Pinned:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if g1.Scope != storage.MemoryScopeGlobal || g1.ProjectID != "" || !g1.Pinned || g1.Origin != storage.MemoryOriginAuto {
		t.Fatalf("unexpected global memory: %+v", g1)
	}

	// Duplicate content in same scope deduplicates and returns the same ID.
	g1Dup, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{
		Scope:   storage.MemoryScopeGlobal,
		Kind:    storage.MemoryKindPreference,
		Content: "  回复始终保持中文简洁风格  ",
		Origin:  storage.MemoryOriginManual,
	})
	if err != nil {
		t.Fatal(err)
	}
	if g1Dup.ID != g1.ID || g1Dup.Kind != storage.MemoryKindPreference || !g1Dup.Pinned {
		t.Fatalf("expected dedupe update keeping ID and pin: %+v", g1Dup)
	}

	pA, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{
		Scope:     storage.MemoryScopeProject,
		ProjectID: "proj_a",
		Kind:      storage.MemoryKindLesson,
		Content:   "不要动 8443 端口",
		Origin:    storage.MemoryOriginManual,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Project B sees global memory, NOT Project A's memory.
	bAll, err := db.ListScopedMemories(ctx, "all", "proj_b", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(bAll) != 1 || bAll[0].ID != g1.ID {
		t.Fatalf("proj_b should only see global memory, got %+v", bAll)
	}

	// Project B cannot edit or delete Project A's memory.
	if _, err := db.UpdateScopedMemory(ctx, "proj_b", pA.ID, storage.UpdateMemoryPatch{Kind: storage.MemoryKindFact, Content: "hijack"}); err == nil {
		t.Fatal("expected cross-project update to fail")
	}
	if err := db.DeleteScopedMemory(ctx, "proj_b", pA.ID); err == nil {
		t.Fatal("expected cross-project delete to fail")
	}

	// Project A can promote its memory to global.
	pinnedTrue := true
	promoted, err := db.UpdateScopedMemory(ctx, "proj_a", pA.ID, storage.UpdateMemoryPatch{
		Kind:    storage.MemoryKindConstraint,
		Content: "不要动 8443 端口（全局生效）",
		Scope:   storage.MemoryScopeGlobal,
		Pinned:  &pinnedTrue,
	})
	if err != nil {
		t.Fatal(err)
	}
	if promoted.Scope != storage.MemoryScopeGlobal || promoted.ProjectID != "" || !promoted.Pinned {
		t.Fatalf("expected promoted global memory: %+v", promoted)
	}

	// Now Project B sees both global memories.
	bAll, err = db.ListScopedMemories(ctx, "all", "proj_b", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(bAll) != 2 {
		t.Fatalf("expected 2 global memories visible to proj_b, got %+v", bAll)
	}

	// Record hits and confirm increment.
	if err := db.RecordMemoryHits(ctx, []string{g1.ID, promoted.ID}); err != nil {
		t.Fatal(err)
	}
	globals, err := db.ListScopedMemories(ctx, storage.MemoryScopeGlobal, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range globals {
		if m.HitCount != 1 {
			t.Fatalf("expected hit_count=1 for %s, got %d", m.ID, m.HitCount)
		}
	}
}

func TestSearchHistoryByScope(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	for _, s := range []struct {
		ses, run, proj, src, txt string
		at                       time.Time
	}{
		{"ses_a1", "run_a1", "proj_a", "doc_a1", "deployment port 19447 config alpha_token", t0},
		{"ses_a2", "run_a2", "proj_a", "doc_a2", "deployment retry policy alpha_token", t0.Add(time.Minute)},
		{"ses_b1", "run_b1", "proj_b", "doc_b1", "other project deployment alpha_token", t0.Add(2 * time.Minute)},
	} {
		if err := db.CreateSession(ctx, storage.Session{ID: s.ses, CreatedAt: s.at, UpdatedAt: s.at}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateTurn(ctx, storage.Turn{ID: "turn_" + s.ses, SessionID: s.ses, UserInput: "hi", Status: "open", CreatedAt: s.at}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateRun(ctx, storage.Run{
			ID:        s.run,
			SessionID: s.ses,
			TurnID:    "turn_" + s.ses,
			ProjectID: s.proj,
			Status:    domain.RunCompleted,
			CreatedAt: s.at,
			UpdatedAt: s.at,
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.IndexHistory(ctx, storage.HistoryDoc{
			SourceID:  s.src,
			SessionID: s.ses,
			RawText:   s.txt,
			CreatedAt: s.at,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Session scope only returns ses_a1.
	hits, err := db.SearchHistoryByScope(ctx, "session", "ses_a1", "proj_a", "alpha_token", 10)
	if err != nil || len(hits) != 1 || hits[0].SourceID != "doc_a1" {
		t.Fatalf("session scope got %+v err=%v", hits, err)
	}

	// Project scope returns ses_a2 (newer) and ses_a1, excluding ses_b1.
	hits, err = db.SearchHistoryByScope(ctx, "project", "ses_a1", "proj_a", "alpha_token", 10)
	if err != nil || len(hits) != 2 || hits[0].SourceID != "doc_a2" || hits[1].SourceID != "doc_a1" {
		t.Fatalf("project scope got %+v err=%v", hits, err)
	}

	// All scope returns all 3 newest-first.
	hits, err = db.SearchHistoryByScope(ctx, "all", "ses_a1", "proj_a", "alpha_token", 10)
	if err != nil || len(hits) != 3 || hits[0].SourceID != "doc_b1" {
		t.Fatalf("all scope got %+v err=%v", hits, err)
	}
}
