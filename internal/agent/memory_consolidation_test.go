package agent

import (
	"context"
	"encoding/json"
	"fmt"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestDynamicLongTermMemoryRecallPinnedTopKAndCaps(t *testing.T) {
	ctx := t.Context()
	m, db, _ := testManager(t, &mockprovider.Mock{})
	projectID, err := m.MemoryProjectID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindConstraint, Content: "始终使用中文简洁回复", Pinned: true})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if _, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindFact, Content: fmt.Sprintf("globalrecall entry %02d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindFact, Content: "unrelated global detail"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if _, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: projectID, Kind: storage.MemoryKindFact, Content: fmt.Sprintf("projectrecall entry %02d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	chinese, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: projectID, Kind: storage.MemoryKindFact, Content: "项目检索策略使用 SQLite FTS5 索引"})
	if err != nil {
		t.Fatal(err)
	}

	text, hits, err := m.dynamicMemoryContext(ctx, projectID, "globalrecall projectrecall 检索")
	if err != nil {
		t.Fatal(err)
	}
	sections := strings.Split(text, "\n\n")
	if len(sections) != 2 {
		t.Fatalf("expected global and project sections: %s", text)
	}
	if len(sections[0]) > globalMemoryBytes || len(sections[1]) > confirmedMemoryBytes {
		t.Fatalf("memory byte caps exceeded: global=%d project=%d", len(sections[0]), len(sections[1]))
	}
	if strings.Count(sections[0], "\n") != globalMemoryLimit || strings.Count(sections[1], "\n") != confirmedMemoryLimit {
		t.Fatalf("memory item caps exceeded: global=%d project=%d\n%s", strings.Count(sections[0], "\n"), strings.Count(sections[1], "\n"), text)
	}
	if !strings.Contains(text, pinned.Content) || !strings.Contains(text, chinese.Content) || strings.Contains(text, "unrelated global detail") {
		t.Fatalf("pinned/FTS selection failed:\n%s", text)
	}
	foundPinned, foundChinese := false, false
	for _, hit := range hits {
		foundPinned = foundPinned || hit.ID == pinned.ID
		foundChinese = foundChinese || hit.ID == chinese.ID
	}
	if !foundPinned || !foundChinese {
		t.Fatalf("recall audit missed injected rows: %+v", hits)
	}
	_, ids, err := m.longTermMemoryContext(ctx, projectID, "检索")
	if err != nil || len(ids) == 0 {
		t.Fatalf("longTermMemoryContext input compatibility: %+v, %v", ids, err)
	}
}

func TestDynamicMemoryByteCaps(t *testing.T) {
	ctx := t.Context()
	m, db, _ := testManager(t, &mockprovider.Mock{})
	projectID, err := m.MemoryProjectID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if _, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindFact, Content: "globalbytecap " + strings.Repeat("字", 480)}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: projectID, Kind: storage.MemoryKindFact, Content: "projectbytecap " + strings.Repeat("字", 480)}); err != nil {
			t.Fatal(err)
		}
	}
	text, hits, err := m.dynamicMemoryContext(ctx, projectID, "globalbytecap projectbytecap")
	if err != nil {
		t.Fatal(err)
	}
	sections := strings.Split(text, "\n\n")
	if len(sections) != 2 || len(sections[0]) > globalMemoryBytes || len(sections[1]) > confirmedMemoryBytes {
		t.Fatalf("dynamic byte caps: global=%d project=%d", len(sections[0]), len(sections[1]))
	}
	if len(hits) == 0 || len(hits) > globalMemoryLimit+confirmedMemoryLimit {
		t.Fatalf("dynamic byte-cap hits = %+v", hits)
	}
}

func TestRunPersistsMemoryRecallAuditAndHitCounts(t *testing.T) {
	ctx := t.Context()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{textOnly(" recalled ")}}
	m, db, _ := testManager(t, mock)
	m.SkipPlanner, m.DisableRepoMap, m.DisableSnapshots = true, true, true
	projectID, err := m.MemoryProjectID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pinned, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindConstraint, Content: "始终使用中文回复", Pinned: true})
	match, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: projectID, Kind: storage.MemoryKindFact, Content: "项目检索策略使用 SQLite FTS5 索引"})
	if _, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: projectID, Kind: storage.MemoryKindFact, Content: "完全无关的旧事实"}); err != nil {
		t.Fatal(err)
	}
	session, _ := m.CreateSession(ctx)
	run, err := m.RunMessage(ctx, session.ID, "请回忆项目检索策略")
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("run = %+v, %v", run, err)
	}
	body := messageText(mock.Requests[len(mock.Requests)-1].Messages)
	if !strings.Contains(body, pinned.Content) || !strings.Contains(body, match.Content) || strings.Contains(body, "完全无关的旧事实") {
		t.Fatalf("dynamic memory prompt:\n%s", body)
	}
	events, err := db.ListEvents(ctx, run.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var recall struct {
		Memories []MemoryRecallItem `json:"memories"`
	}
	found := false
	for _, event := range events {
		if event.Type == "memory.recall" {
			found = true
			if err := json.Unmarshal(event.Payload, &recall); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !found || len(recall.Memories) != 2 {
		t.Fatalf("memory.recall event = %+v", recall)
	}
	rows, _ := db.ListAllMemoriesForConsolidation(ctx)
	for _, row := range rows {
		if (row.ID == pinned.ID || row.ID == match.ID) && (row.HitCount != 1 || row.LastHitAt == "") {
			t.Fatalf("memory hit not recorded: %+v", row)
		}
	}
}

func TestConsolidatorPreviewSuggestionsDoNotMutateAndApplyIsAudited(t *testing.T) {
	ctx := t.Context()
	m, db, _ := testManager(t, &mockprovider.Mock{})
	commonA, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindPreference, Content: "默认使用中文简洁回复"})
	commonB, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_b", Kind: storage.MemoryKindPreference, Content: "默认使用中文简洁回复"})
	mergeTarget, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindLesson, Content: "部署使用 SQLite WAL 模式", Pinned: true, SourceSessionID: "ses_merge", SourceRunID: "run_merge"})
	mergeSource, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindLesson, Content: "部署使用 SQLite WAL 模式，并开启外键", SourceSessionID: "ses_merge_source", SourceRunID: "run_merge_source"})
	longRow, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindFact, Content: strings.Repeat("verbose audit line with details。", 12)})
	before, err := db.ListAllMemoriesForConsolidation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := m.BuildMemoryConsolidationPreview(ctx, storage.MemoryScopeAll, "")
	if err != nil {
		t.Fatal(err)
	}
	after, _ := db.ListAllMemoriesForConsolidation(ctx)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("preview mutated formal memories:\nbefore=%+v\nafter=%+v", before, after)
	}
	types := map[string]int{}
	ids := make([]string, 0, len(preview.Operations))
	for _, op := range preview.Operations {
		types[op.Type]++
		ids = append(ids, op.ID)
		if op.ID == "" || op.Before == "" || op.Reason == "" {
			t.Fatalf("unauditable operation: %+v", op)
		}
	}
	for _, typ := range []string{storage.MemoryOperationPromote, storage.MemoryOperationMerge, storage.MemoryOperationCompress} {
		if types[typ] == 0 {
			t.Fatalf("missing %s suggestion: types=%+v preview=%+v", typ, types, preview)
		}
	}
	now := time.Now()
	job := storage.MemoryJob{ID: "memjob_preview_test", Scope: storage.MemoryScopeAll, Kind: storage.MemoryJobKindPreview, Status: storage.MemoryJobDone, Attempts: 1, Preview: preview, CreatedAt: now, UpdatedAt: now}
	if err := db.SaveMemoryJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	applied, err := m.ApplyMemoryConsolidation(ctx, job.ID, ids)
	if err != nil {
		t.Fatal(err)
	}
	if applied.Status != storage.MemoryJobApplied {
		t.Fatalf("applied status = %+v", applied)
	}
	var result storage.MemoryApplyResult
	if err := json.Unmarshal(applied.Result, &result); err != nil || len(result.AppliedOperationIDs) != len(ids) {
		t.Fatalf("apply result = %+v, %v", result, err)
	}
	again, err := m.ApplyMemoryConsolidation(ctx, job.ID, ids)
	if err != nil || string(again.Result) != string(applied.Result) {
		t.Fatalf("repeat apply = %+v, %v", again, err)
	}
	rows, _ := db.ListAllMemoriesForConsolidation(ctx)
	byID := map[string]storage.ProjectMemory{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	if byID[commonA.ID].Scope != storage.MemoryScopeGlobal || byID[commonA.ID].Status != storage.MemoryStatusActive {
		t.Fatalf("cross-project promotion not applied: %+v", byID[commonA.ID])
	}
	if _, ok := byID[commonB.ID]; ok {
		t.Fatalf("promoted duplicate was not archived: %+v", commonB.ID)
	}
	if _, ok := byID[mergeSource.ID]; ok {
		t.Fatalf("merged duplicate was not archived: %+v", mergeSource.ID)
	}
	if byID[mergeTarget.ID].SourceRunID != "run_merge" || byID[mergeTarget.ID].Content == mergeTarget.Content {
		t.Fatalf("merge lost source or content: %+v", byID[mergeTarget.ID])
	}
	if byID[longRow.ID].Content == longRow.Content {
		t.Fatalf("long entry was not compressed: %+v", byID[longRow.ID])
	}
}

func TestConsolidatorSuggestsSoftArchiveForStaleZeroHitMemory(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	rows := []storage.ProjectMemory{
		{ID: "mem_stale", Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindFact, Status: storage.MemoryStatusActive, Content: "old unused project detail", UpdatedAt: now.Add(-45 * 24 * time.Hour).Format(time.RFC3339Nano)},
		{ID: "mem_pinned", Scope: storage.MemoryScopeProject, ProjectID: "proj_a", Kind: storage.MemoryKindConstraint, Status: storage.MemoryStatusActive, Pinned: true, Content: "始终保留的约束", UpdatedAt: now.Add(-45 * 24 * time.Hour).Format(time.RFC3339Nano)},
	}
	preview, err := NewConsolidator(rawConsolidationStore{rows: rows}, func() time.Time { return now }).BuildPreview(t.Context(), storage.MemoryScopeProject, "proj_a")
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Operations) != 1 || preview.Operations[0].Type != storage.MemoryOperationArchive || preview.Operations[0].MemoryID != "mem_stale" {
		t.Fatalf("stale archive preview = %+v", preview)
	}
	if preview.Operations[0].After != "" || !strings.Contains(preview.Operations[0].Reason, "零命中") {
		t.Fatalf("soft archive operation = %+v", preview.Operations[0])
	}
}

func TestMemoryJobCrashRecoveryAndFailedRetry(t *testing.T) {
	ctx := t.Context()
	m, db, _ := testManager(t, &mockprovider.Mock{})
	if _, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindFact, Content: "recoverable memory"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	stale := storage.MemoryJob{ID: "memjob_crashed", Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryJobKindPreview, Status: storage.MemoryJobRunning, Attempts: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.SaveMemoryJob(ctx, stale); err != nil {
		t.Fatal(err)
	}
	if err := m.RecoverMemoryJobs(ctx); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	recovered, err := m.WaitMemoryJob(waitCtx, stale.ID)
	if err != nil || recovered.Status != storage.MemoryJobDone || recovered.Attempts != 2 {
		t.Fatalf("recovered job = %+v, %v", recovered, err)
	}
	failed := storage.MemoryJob{ID: "memjob_retry", Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryJobKindPreview, Status: storage.MemoryJobFailed, Attempts: 1, LastError: "temporary", CreatedAt: now, UpdatedAt: now}
	if err := db.SaveMemoryJob(ctx, failed); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RetryMemoryJob(ctx, failed.ID); err != nil {
		t.Fatal(err)
	}
	retried, err := m.WaitMemoryJob(waitCtx, failed.ID)
	if err != nil || retried.Status != storage.MemoryJobDone || retried.Attempts != 2 {
		t.Fatalf("retried job = %+v, %v", retried, err)
	}
	if err := m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

type blockingConsolidationStore struct {
	storage.Store
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *blockingConsolidationStore) ListAllMemoriesForConsolidation(ctx context.Context) ([]storage.ProjectMemory, error) {
	s.once.Do(func() { close(s.started) })
	select {
	case <-s.release:
		return s.Store.ListAllMemoriesForConsolidation(ctx)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestConcurrentMemoryPreviewCreationReusesOneJob(t *testing.T) {
	ctx := t.Context()
	m, db, _ := testManager(t, &mockprovider.Mock{})
	if _, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindFact, Content: "concurrent preview memory"}); err != nil {
		t.Fatal(err)
	}
	blocked := &blockingConsolidationStore{Store: db, started: make(chan struct{}), release: make(chan struct{})}
	m.Store = blocked
	const callers = 8
	start := make(chan struct{})
	ids := make(chan string, callers)
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			job, err := m.StartMemoryConsolidation(ctx, storage.MemoryScopeGlobal, "")
			if err != nil {
				errs <- err
				return
			}
			ids <- job.ID
		}()
	}
	close(start)
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent preview: %v", err)
	}
	var first string
	count := 0
	for id := range ids {
		count++
		if first == "" {
			first = id
		} else if first != id {
			t.Fatalf("concurrent previews created multiple jobs: %q != %q", first, id)
		}
	}
	if count != callers {
		t.Fatalf("got %d successful callers", count)
	}
	select {
	case <-blocked.started:
	case <-time.After(time.Second):
		t.Fatal("preview worker did not start")
	}
	close(blocked.release)
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	job, err := m.WaitMemoryJob(waitCtx, first)
	if err != nil || job.Status != storage.MemoryJobDone {
		t.Fatalf("shared preview = %+v, %v", job, err)
	}
	if err := m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestMemoryJobShutdownCancelsAndPersistsBeforeStoreCloses(t *testing.T) {
	ctx := t.Context()
	m, db, _ := testManager(t, &mockprovider.Mock{})
	blocked := &blockingConsolidationStore{Store: db, started: make(chan struct{}), release: make(chan struct{})}
	m.Store = blocked
	job, err := m.StartMemoryConsolidation(ctx, storage.MemoryScopeGlobal, "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked.started:
	case <-time.After(time.Second):
		t.Fatal("memory worker did not start")
	}
	shutdownCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := m.Shutdown(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	stored, err := db.GetMemoryJob(ctx, job.ID)
	if err != nil || stored.Status != storage.MemoryJobFailed || stored.Attempts != 1 {
		t.Fatalf("shutdown memory job = %+v, %v", stored, err)
	}
	// Recovery after shutdown must not schedule new work.
	if err := m.RecoverMemoryJobs(ctx); err != nil {
		t.Fatal(err)
	}
	stored, _ = db.GetMemoryJob(ctx, job.ID)
	if stored.Status != storage.MemoryJobFailed {
		t.Fatalf("shutdown recovery rescheduled work: %+v", stored)
	}
}

func TestAutomaticMemoryConsolidationOnlyCreatesPreview(t *testing.T) {
	ctx := t.Context()
	m, db, _ := testManager(t, &mockprovider.Mock{})
	m.MemoryConsolidationThreshold = 1
	projectID, err := m.MemoryProjectID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: projectID, Kind: storage.MemoryKindFact, Content: "automatic preview first"})
	second, _ := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: projectID, Kind: storage.MemoryKindFact, Content: "automatic preview second"})
	m.maybeScheduleMemoryConsolidation(ctx, storage.Run{ProjectID: projectID})
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	jobs, err := db.ListMemoryJobs(ctx, storage.MemoryScopeProject, projectID, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("automatic jobs = %+v, %v", jobs, err)
	}
	job, err := m.WaitMemoryJob(waitCtx, jobs[0].ID)
	if err != nil || job.Status != storage.MemoryJobDone {
		t.Fatalf("automatic preview = %+v, %v", job, err)
	}
	rows, _ := db.ListScopedMemories(ctx, storage.MemoryScopeProject, projectID, 10)
	if len(rows) != 2 {
		t.Fatalf("automatic preview applied changes: %+v", rows)
	}
	for _, row := range rows {
		if (row.ID == first.ID || row.ID == second.ID) && row.Status != storage.MemoryStatusActive {
			t.Fatalf("automatic preview archived memory: %+v", row)
		}
	}
	if err := m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

type rawConsolidationStore struct {
	storage.Store
	rows []storage.ProjectMemory
}

func (s rawConsolidationStore) ListAllMemoriesForConsolidation(context.Context) ([]storage.ProjectMemory, error) {
	return append([]storage.ProjectMemory(nil), s.rows...), nil
}

func TestConsolidationPreviewRedactsLegacyCredentials(t *testing.T) {
	const secret = "sk-1234567890abcdefghij123456"
	row := storage.ProjectMemory{ID: "mem_legacy_secret", Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindFact, Status: storage.MemoryStatusActive, Content: secret + strings.Repeat(" verbose detail。", 30), UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	store := rawConsolidationStore{rows: []storage.ProjectMemory{row}}
	preview, err := NewConsolidator(store, time.Now).BuildPreview(t.Context(), storage.MemoryScopeGlobal, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Operations) != 1 {
		t.Fatalf("expected compression preview: %+v", preview)
	}
	op := preview.Operations[0]
	if strings.Contains(op.Before, secret) || strings.Contains(op.After, secret) || !strings.Contains(op.Before, "[REDACTED]") || !strings.Contains(op.After, "[REDACTED]") {
		t.Fatalf("preview leaked legacy credential: %+v", op)
	}
}
