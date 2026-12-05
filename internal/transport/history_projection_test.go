package transport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

type projectionOnlyStore struct{ *sqlite.DB }

func (s projectionOnlyStore) LatestCheckpoint(context.Context, string) ([]byte, error) {
	return nil, errors.New("full checkpoint must not be read")
}

func TestHistoryRunViewsUseProjectionNotFullCheckpoint(t *testing.T) {
	t.Setenv("CLOUD_HARNESS_CONFIG", t.TempDir()+"/config.json")
	m, _ := newServer(t)
	m.Workspace = t.TempDir()
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	run := storage.Run{ID: "run_projection", SessionID: session.ID, TurnID: "turn_projection", Status: domain.RunCompleted, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := m.Store.CreateRun(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if err := m.Store.SaveCheckpoint(t.Context(), run.ID, 1, []byte(`{"approval_mode":"safe","reasoning_effort":"high","policy":{"workspace":"`+m.Workspace+`"},"messages":[{"content":"not needed"}]}`), now); err != nil {
		t.Fatal(err)
	}
	m.Store = projectionOnlyStore{DB: m.Store.(*sqlite.DB)}
	server := &Server{Manager: &agent.Manager{Store: m.Store, Workspace: "/fallback"}}
	got := server.runView(t.Context(), run)
	if got.ApprovalMode != "safe" || got.ReasoningEffort != "high" || got.Workspace != m.Workspace {
		t.Fatalf("projected view = %+v", got)
	}
	runs, err := m.Store.ListRuns(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	choices := server.runPublicChoices(t.Context(), runs)
	got = server.runViewWithChoices(t.Context(), run, choices)
	if got.ApprovalMode != "safe" || got.Workspace != m.Workspace {
		t.Fatalf("batch projected view = %+v", got)
	}
}

func TestHistoryPatchSessionBodyLimit(t *testing.T) {
	t.Setenv("CLOUD_HARNESS_CONFIG", t.TempDir()+"/config.json")
	m, _ := newServer(t)
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h := (&Server{Manager: m, MaxBodyBytes: 32}).Handler()
	body := `{"archived":true,"padding":"` + strings.Repeat("x", 128) + `"}`
	req := httptest.NewRequest(http.MethodPatch, "/v1/sessions/"+session.ID, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized PATCH status=%d body=%s", rec.Code, rec.Body.String())
	}
}
