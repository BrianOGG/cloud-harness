package transport

import (
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/snapshot"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

func TestSessionRewindPreviewChatAndCodeRestoreAPI(t *testing.T) {
	testSessionRewind(t, false)
}

func TestSessionRewindPreservesChatWhenWorkspaceIsUnavailable(t *testing.T) {
	testSessionRewind(t, true)
}

func testSessionRewind(t *testing.T, offline bool) {
	t.Helper()
	ctx := context.Background()
	ws := t.TempDir()
	targetFile := filepath.Join(ws, "note.txt")
	if err := os.WriteFile(targetFile, []byte("v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "rewind-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	wsID, err := snapshot.WorkspaceIDForPath(ws)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 10, 15, 0, 0, time.UTC)
	if err := db.CreateSession(ctx, storage.Session{ID: "ses_1", WorkspacePath: ws, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTurn(ctx, storage.Turn{ID: "trn_1", SessionID: "ses_1", UserInput: "update note", Status: "completed", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRun(ctx, storage.Run{
		ID: "run_1", SessionID: "ses_1", TurnID: "trn_1", WorkspaceID: wsID, WorkspacePath: ws,
		Status: domain.RunCompleted, Budget: domain.DefaultBudget(), Version: 1, FinalAnswer: "updated",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	snapper, err := snapshot.Open(ws, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := snapper.Snapshot(ctx, "run_1/batch-1/pre"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetFile, []byte("v2 changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := snapper.Snapshot(ctx, "run_1/batch-1/post"); err != nil {
		t.Fatal(err)
	}

	const token = "rewind-api-test-token-123456"
	m := &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, Workspace: ws, OwnerID: "api"}
	h := (&Server{Manager: m, Token: token}).Handler()
	do := func(method, path, body, auth string) *httptest.ResponseRecorder {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, r)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Auth guard check
	if rec := do(http.MethodGet, "/v1/sessions/ses_1/rewind?run_id=run_1", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET rewind = %d", rec.Code)
	}
	if rec := do(http.MethodPost, "/v1/sessions/ses_1/rewind", `{"run_id":"run_1","mode":"chat"}`, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated POST rewind = %d", rec.Code)
	}

	// Preview detects code change on note.txt
	rec := do(http.MethodGet, "/v1/sessions/ses_1/rewind?run_id=run_1", "", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", rec.Code, rec.Body.String())
	}
	var preview sessionRewindPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Prompt != "update note" || !preview.IsLatestTurn || !preview.HasCodeChanges || len(preview.ChangedFiles) != 1 || preview.ChangedFiles[0].Path != "note.txt" {
		t.Fatalf("unexpected preview: %+v", preview)
	}

	if offline {
		moved := ws + "-moved"
		if err := os.Rename(ws, moved); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Rename(moved, ws) })
		unavailable := do(http.MethodGet, "/v1/sessions/ses_1/rewind?run_id=run_1", "", token)
		var latest sessionRewindPreview
		if err := json.Unmarshal(unavailable.Body.Bytes(), &latest); err != nil || unavailable.Code != http.StatusOK || !latest.CodeUnavailable || latest.HasCodeChanges {
			t.Fatalf("unavailable preview: %d %+v %v", unavailable.Code, latest, err)
		}

		all := do(http.MethodPost, "/v1/sessions/ses_1/rewind", `{"run_id":"run_1","mode":"all"}`, token)
		if all.Code != http.StatusConflict {
			t.Fatalf("all rewind must refuse: %d %s", all.Code, all.Body.String())
		}
		runs, err := db.ListRuns(ctx, "ses_1")
		if err != nil || len(runs) != 1 || runs[0].FinalAnswer != "updated" {
			t.Fatalf("conversation changed: %+v %v", runs, err)
		}

		chat := do(http.MethodPost, "/v1/sessions/ses_1/rewind", `{"run_id":"run_1","mode":"chat"}`, token)
		if chat.Code != http.StatusOK {
			t.Fatalf("explicit chat rewind = %d %s", chat.Code, chat.Body.String())
		}
		got, err := os.ReadFile(filepath.Join(moved, "note.txt"))
		if err != nil || string(got) != "v2 changed\n" {
			t.Fatalf("workspace changed: %q %v", got, err)
		}
		return
	}

	// Execute mode="all" restores workspace file AND removes run_1
	rec = do(http.MethodPost, "/v1/sessions/ses_1/rewind", `{"run_id":"run_1","mode":"all"}`, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("rewind status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp sessionRewindResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Prompt != "update note" || resp.DeletedRuns != 1 || resp.RestoredFiles != 1 || resp.SafetySnapshotID == "" {
		t.Fatalf("unexpected rewind response: %+v", resp)
	}
	data, err := os.ReadFile(targetFile)
	if err != nil || string(data) != "v1\n" {
		t.Fatalf("workspace file not restored: got=%q err=%v", string(data), err)
	}
	runs, err := db.ListRuns(ctx, "ses_1")
	if err != nil || len(runs) != 0 {
		t.Fatalf("runs after rewind=%+v err=%v", runs, err)
	}
}

func TestSessionRewindRejectsActiveRunAndActiveGoal(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "rewind-conflict.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	now := time.Date(2026, 12, 3, 10, 20, 0, 0, time.UTC)
	if err := db.CreateSession(ctx, storage.Session{ID: "ses_c", WorkspacePath: ws, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTurn(ctx, storage.Turn{ID: "trn_1", SessionID: "ses_c", UserInput: "first", Status: "completed", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRun(ctx, storage.Run{
		ID: "run_1", SessionID: "ses_c", TurnID: "trn_1", WorkspacePath: ws,
		Status: domain.RunCompleted, Budget: domain.DefaultBudget(), Version: 1,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTurn(ctx, storage.Turn{ID: "trn_2", SessionID: "ses_c", UserInput: "running", Status: "running", CreatedAt: now.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRun(ctx, storage.Run{
		ID: "run_2", SessionID: "ses_c", TurnID: "trn_2", WorkspacePath: ws,
		Status: domain.RunRunning, Budget: domain.DefaultBudget(), Version: 1,
		CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}

	const token = "rewind-conflict-token-123456"
	h := (&Server{Manager: &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, Workspace: ws, OwnerID: "api"}, Token: token}).Handler()
	postRewind := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/sessions/ses_c/rewind", strings.NewReader(`{"run_id":"run_1","mode":"chat"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Active run blocks rewind with 409 Conflict.
	if rec := postRewind(); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 while run active, got %d: %s", rec.Code, rec.Body.String())
	}

	// Mark run_2 completed, then start an active persistent goal: still 409 Conflict.
	r2, err := db.GetRun(ctx, "run_2")
	if err != nil {
		t.Fatal(err)
	}
	r2.Status = domain.RunCompleted
	if err := db.CompareAndSwapRun(ctx, r2, r2.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateGoal(ctx, storage.Goal{
		SessionID: "ses_c", Objective: "keep shipping", Status: storage.GoalStatusActive,
		MaxTurns: 10, MaxSeconds: 600, MaxTokens: 100000,
	}); err != nil {
		t.Fatal(err)
	}
	if rec := postRewind(); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 while goal active, got %d: %s", rec.Code, rec.Body.String())
	}
}
