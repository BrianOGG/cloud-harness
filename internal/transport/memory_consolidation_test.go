package transport

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func waitMemoryHTTPJob(t *testing.T, h http.Handler, id string) storage.MemoryJob {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		w := modelConfigRequest(t, h, http.MethodGet, "/v1/project-memories/jobs/"+id, nil, http.StatusOK, "")
		var job storage.MemoryJob
		if err := json.Unmarshal(w.Body.Bytes(), &job); err != nil {
			t.Fatal(err)
		}
		if job.Status == storage.MemoryJobDone || job.Status == storage.MemoryJobFailed || job.Status == storage.MemoryJobApplied {
			return job
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("memory job %s did not finish", id)
	return storage.MemoryJob{}
}

func TestMemoryConsolidationHTTPPreviewApplyConflictRestoreAndRecall(t *testing.T) {
	ctx := t.Context()
	m, h := newServer(t)
	m.Workspace = t.TempDir()
	m.SkipPlanner, m.DisableRepoMap, m.DisableSnapshots = true, true, true
	const collection = "/v1/project-memories"

	global := modelConfigRequest(t, h, http.MethodPost, collection, map[string]any{
		"scope": "global", "kind": "constraint", "content": "始终使用中文简洁回复", "pinned": true,
	}, http.StatusCreated, "")
	if strings.Contains(global.Body.String(), "api_key") {
		t.Fatal("unexpected credential field")
	}
	modelConfigRequest(t, h, http.MethodPost, collection, map[string]any{
		"scope": "project", "kind": "lesson", "content": "部署使用 SQLite WAL 模式",
	}, http.StatusCreated, "")
	modelConfigRequest(t, h, http.MethodPost, collection, map[string]any{
		"scope": "project", "kind": "lesson", "content": "部署使用 SQLite WAL 模式，并开启外键",
	}, http.StatusCreated, "")
	modelConfigRequest(t, h, http.MethodPost, collection, map[string]any{
		"scope": "project", "kind": "fact", "content": "transport recall 检索策略使用 FTS5 索引",
	}, http.StatusCreated, "")

	previewResponse := modelConfigRequest(t, h, http.MethodPost, collection+"/consolidations/preview", map[string]string{"scope": "project"}, http.StatusAccepted, "")
	var previewJob storage.MemoryJob
	if err := json.Unmarshal(previewResponse.Body.Bytes(), &previewJob); err != nil {
		t.Fatal(err)
	}
	if previewJob.ID == "" || previewJob.Scope != storage.MemoryScopeProject || previewJob.Kind != storage.MemoryJobKindPreview || previewJob.Status != storage.MemoryJobPending {
		t.Fatalf("preview job = %+v", previewJob)
	}
	var wire map[string]any
	if err := json.Unmarshal(previewResponse.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	if _, ok := wire["preview"].(map[string]any); !ok {
		t.Fatalf("preview job JSON missing preview object: %s", previewResponse.Body)
	}
	job := waitMemoryHTTPJob(t, h, previewJob.ID)
	if job.Status != storage.MemoryJobDone || len(job.Preview.Operations) == 0 || (len(job.Result) != 0 && string(job.Result) != "null") {
		t.Fatalf("completed preview = %+v", job)
	}
	operationIDs := make([]string, 0, len(job.Preview.Operations))
	for _, op := range job.Preview.Operations {
		operationIDs = append(operationIDs, op.ID)
		if op.ID == "" || op.Type == "" || op.MemoryID == "" || op.Before == "" || op.Reason == "" {
			t.Fatalf("operation missing audit fields: %+v", op)
		}
	}
	// Preview is read-only.
	before, err := m.Store.ListScopedMemories(ctx, storage.MemoryScopeProject, mustProjectID(t, m), 20)
	if err != nil || len(before) != 3 {
		t.Fatalf("preview changed formal memories: %+v, %v", before, err)
	}
	applyBody := map[string]any{"operation_ids": operationIDs}
	applyResponse := modelConfigRequest(t, h, http.MethodPost, collection+"/consolidations/"+job.ID+"/apply", applyBody, http.StatusOK, "")
	var applied storage.MemoryJob
	if err := json.Unmarshal(applyResponse.Body.Bytes(), &applied); err != nil {
		t.Fatal(err)
	}
	if applied.Status != storage.MemoryJobApplied || len(applied.Result) == 0 {
		t.Fatalf("apply response = %+v", applied)
	}
	repeat := modelConfigRequest(t, h, http.MethodPost, collection+"/consolidations/"+job.ID+"/apply", applyBody, http.StatusOK, "")
	if repeat.Body.String() != applyResponse.Body.String() {
		t.Fatalf("repeat apply not idempotent:\nfirst=%s\nagain=%s", applyResponse.Body, repeat.Body)
	}

	// A new long entry produces a compression preview; editing it before apply
	// must fail the optimistic before-image check with HTTP 409.
	modelConfigRequest(t, h, http.MethodPost, collection, map[string]any{
		"scope": "project", "kind": "fact", "content": strings.Repeat("long transport detail。", 20),
	}, http.StatusCreated, "")
	conflictPreview := waitMemoryHTTPJob(t, h, startHTTPPreview(t, h, collection))
	if len(conflictPreview.Preview.Operations) != 1 || conflictPreview.Preview.Operations[0].Type != storage.MemoryOperationCompress {
		t.Fatalf("expected compression preview: %+v", conflictPreview)
	}
	op := conflictPreview.Preview.Operations[0]
	modelConfigRequest(t, h, http.MethodPut, collection+"/"+op.MemoryID, map[string]string{"kind": "fact", "content": "changed after preview"}, http.StatusNoContent, "")
	modelConfigRequest(t, h, http.MethodPost, collection+"/consolidations/"+conflictPreview.ID+"/apply", map[string]any{"operation_ids": []string{op.ID}}, http.StatusConflict, "")

	// Soft archive is hidden by default and restore is an explicit idempotent
	// memory transition returning the full memory object.
	restorable, err := m.Store.SaveScopedMemory(ctx, storage.SaveMemoryInput{Scope: storage.MemoryScopeProject, ProjectID: mustProjectID(t, m), Kind: storage.MemoryKindFact, Content: "restorable memory"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Store.ArchiveMemory(ctx, mustProjectID(t, m), restorable.ID, "test archive"); err != nil {
		t.Fatal(err)
	}
	restoredResponse := modelConfigRequest(t, h, http.MethodPost, collection+"/"+restorable.ID+"/restore", nil, http.StatusOK, "")
	var restored storage.ProjectMemory
	if err := json.Unmarshal(restoredResponse.Body.Bytes(), &restored); err != nil || restored.ID != restorable.ID || restored.Status != storage.MemoryStatusActive {
		t.Fatalf("restore = %+v, %v", restored, err)
	}

	jobsResponse := modelConfigRequest(t, h, http.MethodGet, collection+"/jobs?scope=project&limit=10", nil, http.StatusOK, "")
	var jobs []storage.MemoryJob
	if err := json.Unmarshal(jobsResponse.Body.Bytes(), &jobs); err != nil || len(jobs) < 2 {
		t.Fatalf("jobs list = %+v, %v", jobs, err)
	}

	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(ctx, session.ID, "请回忆 transport recall 检索策略")
	if err != nil {
		t.Fatal(err)
	}
	recallResponse := modelConfigRequest(t, h, http.MethodGet, "/v1/runs/"+run.ID+"/memory-recall", nil, http.StatusOK, "")
	var recall []agent.MemoryRecallItem
	if err := json.Unmarshal(recallResponse.Body.Bytes(), &recall); err != nil {
		t.Fatal(err)
	}
	if len(recall) != 2 {
		t.Fatalf("run recall = %+v", recall)
	}
	seenPinned, seenFTS := false, false
	for _, item := range recall {
		if item.ID == "" || item.Scope == "" || item.Score <= 0 || item.Reason == "" {
			t.Fatalf("recall item missing fields: %+v", item)
		}
		seenPinned = seenPinned || item.Pinned
		seenFTS = seenFTS || item.Reason == "fts" || item.Reason == "substring"
	}
	if !seenPinned || !seenFTS {
		t.Fatalf("recall reasons = %+v", recall)
	}
	modelConfigRequest(t, h, http.MethodGet, "/v1/runs/run_missing/memory-recall", nil, http.StatusNotFound, "")
}

func mustProjectID(t *testing.T, m *agent.Manager) string {
	t.Helper()
	projectID, err := m.MemoryProjectID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return projectID
}

func startHTTPPreview(t *testing.T, h http.Handler, collection string) string {
	t.Helper()
	w := modelConfigRequest(t, h, http.MethodPost, collection+"/consolidations/preview", map[string]string{"scope": "project"}, http.StatusAccepted, "")
	var job storage.MemoryJob
	if err := json.Unmarshal(w.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	return job.ID
}
