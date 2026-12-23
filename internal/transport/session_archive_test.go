package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
)

func TestArchiveSessionRunPolicy(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	createTestSession(t, db, "target", now, now)
	createTestSession(t, db, "other", now, now)
	createTestRun(t, db, "running", "target", domain.RunRunning, now)
	createTestRun(t, db, "completed", "target", domain.RunCompleted, now)
	createTestRun(t, db, "unrelated", "other", domain.RunRunning, now)
	if err := db.CreateRun(ctx, storage.Run{
		ID: "waiting", SessionID: "target", Status: domain.RunWaiting, WaitReason: domain.WaitUser,
		Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	for _, input := range []storage.FollowUp{
		{SessionID: "target", RunID: "running", ID: "queue-a", Mode: "next", Content: "a"},
		{SessionID: "other", RunID: "unrelated", ID: "queue-b", Mode: "next", Content: "b"},
	} {
		if _, err := db.SubmitFollowUp(ctx, input, "", false); err != nil {
			t.Fatal(err)
		}
	}
	const token = "synthetic-session-archive-token"
	m := &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, OwnerID: "archive-test"}
	h := (&Server{Manager: m, Token: token}).Handler()
	patch := func(body string, code int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPatch, "/v1/sessions/target", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != code {
			t.Fatalf("PATCH %s: got %d want %d; body: %s", body, rec.Code, code, rec.Body.String())
		}
	}
	requireState := func(archived bool, running, waiting domain.RunStatus) {
		t.Helper()
		session, err := db.GetSession(ctx, "target")
		if err != nil || (session.ArchivedAt != nil) != archived {
			t.Fatalf("archive state: %+v, %v", session, err)
		}
		for id, want := range map[string]domain.RunStatus{
			"running": running, "waiting": waiting, "completed": domain.RunCompleted, "unrelated": domain.RunRunning,
		} {
			run, err := db.GetRun(ctx, id)
			if err != nil || run.Status != want {
				t.Fatalf("%s: got status %s err %v want %s", id, run.Status, err, want)
			}
		}
	}

	patch(`{"archived":true,"run_policy":"require_idle"}`, http.StatusConflict)
	requireState(false, domain.RunRunning, domain.RunWaiting)
	patch(`{"archived":false,"run_policy":"stop_active"}`, http.StatusBadRequest)
	patch(`{"archived":true,"run_policy":"typo"}`, http.StatusBadRequest)
	requireState(false, domain.RunRunning, domain.RunWaiting)
	patch(`{"archived":true}`, http.StatusOK) // Legacy clients can organize without stopping.
	requireState(true, domain.RunRunning, domain.RunWaiting)
	patch(`{"archived":false}`, http.StatusOK)
	patch(`{"archived":true,"run_policy":"stop_active"}`, http.StatusOK)
	requireState(true, domain.RunCancelled, domain.RunCancelled)
	patch(`{"archived":true,"run_policy":"stop_active"}`, http.StatusOK) // Idempotent.
	requireState(true, domain.RunCancelled, domain.RunCancelled)
	for session, want := range map[string]string{"target": "cancelled", "other": "pending"} {
		items, err := db.ListFollowUps(ctx, session)
		if err != nil || len(items) != 1 || items[0].Status != want {
			t.Fatalf("follow-ups for %s: got %+v, %v; want %s", session, items, err, want)
		}
	}

}

type archiveRaceStore struct {
	storage.Store
	now time.Time
}

func (s archiveRaceStore) ArchiveSessionIfIdle(ctx context.Context, id string, cancelQueued bool) (time.Time, error) {
	if err := s.CreateRun(ctx, storage.Run{
		ID: "arrived", SessionID: id, Status: domain.RunRunning,
		Budget: domain.DefaultBudget(), Version: 1, CreatedAt: s.now, UpdatedAt: s.now,
	}); err != nil {
		return time.Time{}, err
	}
	return s.Store.ArchiveSessionIfIdle(ctx, id, cancelQueued)
}

func TestStopAndArchiveKeepsRunThatStartsDuringCancellation(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "archive-race.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	createTestSession(t, db, "target", now, now)
	createTestRun(t, db, "existing", "target", domain.RunRunning, now)
	m := &agent.Manager{Store: archiveRaceStore{Store: db, now: now}, Provider: &mockprovider.Mock{}, OwnerID: "archive-test"}
	h := (&Server{Manager: m, Token: "synthetic-session-archive-token"}).Handler()
	req := httptest.NewRequest(http.MethodPatch, "/v1/sessions/target", strings.NewReader(`{"archived":true,"run_policy":"stop_active"}`))
	req.Header.Set("Authorization", "Bearer synthetic-session-archive-token")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("PATCH: got %d, want 409; body: %s", rec.Code, rec.Body.String())
	}
	session, err := db.GetSession(ctx, "target")
	if err != nil || session.ArchivedAt != nil {
		t.Fatalf("archive state: %+v, %v", session, err)
	}
	for id, want := range map[string]domain.RunStatus{"existing": domain.RunCancelled, "arrived": domain.RunRunning} {
		run, err := db.GetRun(ctx, id)
		if err != nil || run.Status != want {
			t.Fatalf("%s: got status %s err %v want %s", id, run.Status, err, want)
		}
	}
}
