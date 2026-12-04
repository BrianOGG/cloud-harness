package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/migrations"
)

func TestMigration033UpgradesLegacyMemoryAndCreatesDurableIndexes(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy32.db")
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
		if file.Version >= 33 {
			continue
		}
		if _, err := raw.ExecContext(ctx, file.SQL); err != nil {
			t.Fatalf("migration %d: %v", file.Version, err)
		}
		if _, err := raw.ExecContext(ctx, `INSERT INTO schema_migrations VALUES(?, ?, ?)`, file.Version, file.Name, formatTime(time.Now())); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO project_memories(id, scope, project_id, kind, content, origin, pinned, hit_count, source_session_id, source_run_id, updated_at)
		VALUES('mem_old', 'project', 'proj_old', 'fact', '旧库检索记忆', 'manual', 0, 0, 'ses_old', 'run_old', '2026-12-01T00:00:00.000000000Z')`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if version, err := db.SchemaVersion(ctx); err != nil || version != 33 {
		t.Fatalf("schema version = %d, %v", version, err)
	}
	items, err := db.ListScopedMemories(ctx, storage.MemoryScopeProject, "proj_old", 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("legacy rows = %+v, %v", items, err)
	}
	if items[0].Status != storage.MemoryStatusActive || items[0].ArchiveReason != "" || items[0].LastHitAt != "" {
		t.Fatalf("legacy memory did not upgrade to active: %+v", items[0])
	}
	var triggers int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND name LIKE 'project_memories_fts_%'`).Scan(&triggers); err != nil || triggers != 3 {
		t.Fatalf("fts triggers = %d, %v", triggers, err)
	}
	hits, err := db.RecallProjectMemories(ctx, storage.MemoryScopeProject, "proj_old", "旧库检索", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != "mem_old" || hits[0].Reason != "fts" {
		t.Fatalf("legacy FTS backfill: %+v, %v", hits, err)
	}
}

func TestMemoryRecallChinesePinnedArchiveRestoreAndLimits(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	pinned, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindConstraint, Content: "始终使用中文简洁回复", Pinned: true})
	if err != nil {
		t.Fatal(err)
	}
	chinese, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindFact, Content: "项目检索策略使用 SQLite FTS5 索引"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_b", Kind: storage.MemoryKindFact, Content: "另一个项目的检索策略"})
	if err != nil {
		t.Fatal(err)
	}
	archived, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindFact, Content: "归档的检索记录"})
	if err != nil {
		t.Fatal(err)
	}
	archivedRow, err := db.ArchiveMemory(ctx, "proj_a", archived.ID, "stale")
	if err != nil {
		t.Fatal(err)
	}
	archivedAgain, err := db.ArchiveMemory(ctx, "proj_a", archived.ID, "different retry reason")
	if err != nil || archivedAgain.Status != storage.MemoryStatusArchived || archivedAgain.ArchiveReason != archivedRow.ArchiveReason {
		t.Fatalf("idempotent archive = %+v, %v", archivedAgain, err)
	}

	hits, err := db.RecallProjectMemories(ctx, storage.MemoryScopeProject, "proj_a", "检索", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].ID != pinned.ID || hits[1].ID != chinese.ID {
		t.Fatalf("Chinese/pinned recall = %+v", hits)
	}
	if hits[0].Reason != "pinned" || hits[1].Reason != "substring" || hits[1].Score <= 0 {
		t.Fatalf("recall explanation = %+v", hits)
	}
	for _, hit := range hits {
		if hit.ID == archived.ID || hit.ID == other.ID {
			t.Fatalf("archived/cross-project memory recalled: %+v", hit)
		}
	}
	active, err := db.ListScopedMemories(ctx, storage.MemoryScopeProject, "proj_a", 10)
	if err != nil || len(active) != 2 {
		t.Fatalf("default active list = %+v, %v", active, err)
	}
	all, err := db.ListScopedMemoriesIncludingArchived(ctx, storage.MemoryScopeProject, "proj_a", 10)
	if err != nil || len(all) != 3 {
		t.Fatalf("including archived = %+v, %v", all, err)
	}
	restored, err := db.RestoreMemory(ctx, "proj_a", archived.ID)
	if err != nil || restored.Status != storage.MemoryStatusActive || restored.ArchiveReason != "" {
		t.Fatalf("restore = %+v, %v", restored, err)
	}
	restoredAgain, err := db.RestoreMemory(ctx, "proj_a", archived.ID)
	if err != nil || restoredAgain.Status != storage.MemoryStatusActive || restoredAgain.UpdatedAt != restored.UpdatedAt {
		t.Fatalf("idempotent restore = %+v, %v", restoredAgain, err)
	}
	if err := db.RecordMemoryHits(ctx, []string{chinese.ID}); err != nil {
		t.Fatal(err)
	}
	after, err := db.ListScopedMemories(ctx, storage.MemoryScopeProject, "proj_a", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range after {
		if row.ID == chinese.ID && (row.HitCount != 1 || row.LastHitAt == "") {
			t.Fatalf("hit audit = %+v", row)
		}
	}
	for i := 0; i < 20; i++ {
		if _, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindFact, Content: "limitrecall shared token " + string(rune('a'+i))}); err != nil {
			t.Fatal(err)
		}
	}
	limited, err := db.RecallProjectMemories(ctx, storage.MemoryScopeProject, "proj_a", "limitrecall", 3)
	if err != nil || len(limited) != 3 {
		t.Fatalf("limited recall = %+v, %v", limited, err)
	}
}

func TestMemoryRecallGlobalFTSWithoutPinned(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	global, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindLesson, Content: "orbital rendezvous procedures use immutable checkpoints"})
	if err != nil {
		t.Fatal(err)
	}
	project, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindFact, Content: "orbital project local detail"})
	if err != nil {
		t.Fatal(err)
	}
	hits, err := db.RecallProjectMemories(ctx, storage.MemoryScopeGlobal, "", "orbital rendezvous", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != global.ID || hits[0].Reason != "fts" {
		t.Fatalf("global FTS recall = %+v, %v", hits, err)
	}
	projectHits, err := db.RecallProjectMemories(ctx, storage.MemoryScopeProject, "proj_a", "orbital", 10)
	if err != nil || len(projectHits) != 1 || projectHits[0].ID != project.ID {
		t.Fatalf("project FTS recall = %+v, %v", projectHits, err)
	}
}

func TestMemoryFTSTriggersTrackUpdatesAndDeletes(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	row, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindFact, Content: "originalphrase durable index"})
	if err != nil {
		t.Fatal(err)
	}
	assertFTSCount := func(query string, want int) {
		t.Helper()
		var count int
		if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM project_memories_fts WHERE project_memories_fts MATCH ?`, `"`+query+`"`).Scan(&count); err != nil || count != want {
			t.Fatalf("FTS %q = %d, %v", query, count, err)
		}
	}
	assertFTSCount("originalphrase", 1)
	if _, err := db.UpdateScopedMemory(ctx, "", row.ID, storage.UpdateMemoryPatch{Kind: row.Kind, Content: "replacementphrase durable index"}); err != nil {
		t.Fatal(err)
	}
	assertFTSCount("originalphrase", 0)
	assertFTSCount("replacementphrase", 1)
	if err := db.DeleteScopedMemory(ctx, "", row.ID); err != nil {
		t.Fatal(err)
	}
	assertFTSCount("replacementphrase", 0)
}

func TestMemoryJobApplyIsIdempotentAndConflictsAreAtomic(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	row, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindDecision, Content: "use sqlite WAL for durable storage", SourceSessionID: "ses_src", SourceRunID: "run_src"})
	if err != nil {
		t.Fatal(err)
	}
	job := storage.MemoryJob{ID: "memjob_apply", Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryJobKindPreview, Status: storage.MemoryJobDone, Attempts: 1,
		Preview:   storage.MemoryPreview{Operations: []storage.MemoryOperation{{ID: "memop_1", Type: storage.MemoryOperationCompress, MemoryID: row.ID, Before: row.Content, After: "use SQLite WAL", Reason: "compress", Kind: row.Kind}}},
		CreatedAt: now, UpdatedAt: now,
	}
	if err := db.SaveMemoryJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	applied, err := db.ApplyMemoryOperations(ctx, job.ID, []string{"memop_1"}, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if applied.Status != storage.MemoryJobApplied || len(applied.Result) == 0 {
		t.Fatalf("applied job = %+v", applied)
	}
	updated, err := db.ListScopedMemories(ctx, storage.MemoryScopeProject, "proj_a", 10)
	if err != nil || len(updated) != 1 || updated[0].Content != "use SQLite WAL" || updated[0].SourceRunID != "run_src" || updated[0].SourceSessionID != "ses_src" {
		t.Fatalf("applied memory = %+v, %v", updated, err)
	}
	// A later edit must not make an exact retry fail its stale before image.
	if _, err := db.UpdateScopedMemory(ctx, "proj_a", row.ID, storage.UpdateMemoryPatch{Kind: row.Kind, Content: "later manual edit"}); err != nil {
		t.Fatal(err)
	}
	again, err := db.ApplyMemoryOperations(ctx, job.ID, []string{"memop_1"}, now.Add(2*time.Minute))
	if err != nil || string(again.Result) != string(applied.Result) {
		t.Fatalf("idempotent retry = %+v, %v", again, err)
	}

	first, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindFact, Content: "first atomic row"})
	second, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindFact, Content: "second atomic row"})
	if _, err := db.UpdateScopedMemory(ctx, "proj_a", second.ID, storage.UpdateMemoryPatch{Kind: second.Kind, Content: "second changed after preview"}); err != nil {
		t.Fatal(err)
	}
	atomicJob := storage.MemoryJob{ID: "memjob_atomic", Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryJobKindPreview, Status: storage.MemoryJobDone,
		Preview: storage.MemoryPreview{Operations: []storage.MemoryOperation{
			{ID: "memop_first", Type: storage.MemoryOperationCompress, MemoryID: first.ID, Before: first.Content, After: "first compressed", Kind: first.Kind},
			{ID: "memop_second", Type: storage.MemoryOperationCompress, MemoryID: second.ID, Before: second.Content, After: "second compressed", Kind: second.Kind},
		}}, CreatedAt: now, UpdatedAt: now,
	}
	if err := db.SaveMemoryJob(ctx, atomicJob); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ApplyMemoryOperations(ctx, atomicJob.ID, []string{"memop_first", "memop_second"}, now); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	rows, _ := db.ListScopedMemories(ctx, storage.MemoryScopeProject, "proj_a", 20)
	for _, row := range rows {
		if row.ID == first.ID && row.Content != first.Content {
			t.Fatalf("first operation was not rolled back: %+v", row)
		}
	}
	unchanged, err := db.GetMemoryJob(ctx, atomicJob.ID)
	if err != nil || unchanged.Status != storage.MemoryJobDone || len(unchanged.Result) != 0 {
		t.Fatalf("failed apply changed job: %+v, %v", unchanged, err)
	}
	if err := db.DeleteMemoryJob(ctx, atomicJob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetMemoryJob(ctx, atomicJob.ID); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("deleted memory job = %v", err)
	}
	exhausted := storage.MemoryJob{ID: "memjob_exhausted", Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryJobKindPreview, Status: storage.MemoryJobFailed, Attempts: 3, CreatedAt: now, UpdatedAt: now}
	if err := db.SaveMemoryJob(ctx, exhausted); err != nil {
		t.Fatal(err)
	}
	open, err := db.ListOpenMemoryJobs(ctx, storage.MemoryScopeProject, "proj_a", 50)
	if err != nil || len(open) != 0 {
		t.Fatalf("open jobs include completed/exhausted work: %+v, %v", open, err)
	}
}

func TestMemoryJobMergeValidatesSourceBeforeAndPreservesAudit(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	now := time.Now()
	target, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindLesson, Content: "部署使用 SQLite WAL 模式", SourceSessionID: "ses_target", SourceRunID: "run_target"})
	source, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindLesson, Content: "部署使用 SQLite WAL 模式，并开启外键", SourceSessionID: "ses_source", SourceRunID: "run_source"})
	job := storage.MemoryJob{ID: "memjob_merge", Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryJobKindPreview, Status: storage.MemoryJobDone,
		Preview:   storage.MemoryPreview{Operations: []storage.MemoryOperation{{ID: "memop_merge", Type: storage.MemoryOperationMerge, MemoryID: target.ID, Before: target.Content, After: source.Content, Reason: "duplicate", SourceMemoryIDs: []string{source.ID}, SourceBefores: map[string]string{source.ID: source.Content}}}},
		CreatedAt: now, UpdatedAt: now,
	}
	if err := db.SaveMemoryJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpdateScopedMemory(ctx, "proj_a", source.ID, storage.UpdateMemoryPatch{Kind: source.Kind, Content: "source changed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ApplyMemoryOperations(ctx, job.ID, []string{"memop_merge"}, now); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("source conflict = %v", err)
	}
	// Regenerate the before image and apply; audit must retain the source link.
	currentSource, _ := db.ListScopedMemoriesIncludingArchived(ctx, storage.MemoryScopeProject, "proj_a", 10)
	for _, row := range currentSource {
		if row.ID == source.ID {
			source = row
		}
	}
	job.Preview.Operations[0].SourceBefores[source.ID] = source.Content
	if err := db.UpdateMemoryJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	applied, err := db.ApplyMemoryOperations(ctx, job.ID, []string{"memop_merge"}, now)
	if err != nil {
		t.Fatal(err)
	}
	var result storage.MemoryApplyResult
	if err := json.Unmarshal(applied.Result, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Operations) != 1 || len(result.Operations[0].ArchivedSources) != 1 || result.Operations[0].ArchivedSources[0].SourceRunID != "run_source" {
		t.Fatalf("merge audit = %+v", result)
	}
	rows, _ := db.ListScopedMemories(ctx, storage.MemoryScopeProject, "proj_a", 10)
	if len(rows) != 1 || rows[0].ID != target.ID || rows[0].Content != job.Preview.Operations[0].After || rows[0].SourceSessionID != "ses_target" {
		t.Fatalf("merged rows = %+v", rows)
	}
}

func TestSearchHistoryByScopeFilteredMetadataAndTime(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	docs := []storage.HistoryDoc{
		{SourceID: "doc_user_old", SessionID: "ses_filter", RawText: "alpha_token user old", Metadata: json.RawMessage(`{"kind":"user"}`), CreatedAt: base},
		{SourceID: "doc_tool_mid", SessionID: "ses_filter", RawText: "alpha_token tool middle", Metadata: json.RawMessage(`{"kind":"tool"}`), CreatedAt: base.Add(time.Hour)},
		{SourceID: "doc_tool_new", SessionID: "ses_filter", RawText: "alpha_token tool new", Metadata: json.RawMessage(`{"kind":"tool"}`), CreatedAt: base.Add(2 * time.Hour)},
	}
	for _, doc := range docs {
		if err := db.IndexHistory(ctx, doc); err != nil {
			t.Fatal(err)
		}
	}
	legacy, err := db.SearchHistoryByScope(ctx, "session", "ses_filter", "", "alpha_token", 10)
	if err != nil || len(legacy) != 3 {
		t.Fatalf("legacy search = %+v, %v", legacy, err)
	}
	filtered, err := db.SearchHistoryByScopeFiltered(ctx, "session", "ses_filter", "", "alpha_token", 10, storage.HistorySearchFilter{Kind: "tool", From: base.Add(30 * time.Minute), To: base.Add(time.Hour)})
	if err != nil || len(filtered) != 1 || filtered[0].SourceID != "doc_tool_mid" {
		t.Fatalf("filtered search = %+v, %v", filtered, err)
	}
	allTools, err := db.SearchHistoryByScopeFiltered(ctx, "session", "ses_filter", "", "alpha_token", 1, storage.HistorySearchFilter{Kind: "tool"})
	if err != nil || len(allTools) != 1 || allTools[0].SourceID != "doc_tool_new" {
		t.Fatalf("filtered limit/order = %+v, %v", allTools, err)
	}
}

func TestMemorySaveAndApplyRedactCredentials(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	const secret = "sk-1234567890abcdefghij123456"
	row, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindFact, Content: "credential " + secret})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(row.Content, secret) || !strings.Contains(row.Content, "[REDACTED]") {
		t.Fatalf("save did not redact: %q", row.Content)
	}
	job := storage.MemoryJob{ID: "memjob_secret", Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryJobKindPreview, Status: storage.MemoryJobDone,
		Preview:   storage.MemoryPreview{Operations: []storage.MemoryOperation{{ID: "memop_secret", Type: storage.MemoryOperationCompress, MemoryID: row.ID, Before: row.Content, After: "safe " + secret, Kind: row.Kind}}},
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := db.SaveMemoryJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	applied, err := db.ApplyMemoryOperations(ctx, job.ID, []string{"memop_secret"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(applied.Result), secret) {
		t.Fatalf("apply result leaked secret: %s", applied.Result)
	}
	rows, _ := db.ListScopedMemories(ctx, storage.MemoryScopeGlobal, "", 10)
	if len(rows) != 1 || strings.Contains(rows[0].Content, secret) || !strings.Contains(rows[0].Content, "[REDACTED]") {
		t.Fatalf("applied memory = %+v", rows)
	}
}
