package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func decodeGoal(t *testing.T, rec *httptest.ResponseRecorder) storage.Goal {
	t.Helper()
	var goal storage.Goal
	if err := json.Unmarshal(rec.Body.Bytes(), &goal); err != nil {
		t.Fatalf("decode goal %s: %v", rec.Body.String(), err)
	}
	return goal
}

func TestGoalHTTPGetWithoutGoalReturnsNull(t *testing.T) {
	m, _ := newServer(t)
	h := (&Server{Manager: m, Token: approvalTestToken}).Handler()
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	rec := modelConfigRequest(t, h, "GET", "/v1/sessions/"+session.ID+"/goal", nil, http.StatusOK, "")
	if got := strings.TrimSpace(rec.Body.String()); got != "null" {
		t.Fatalf("empty goal response = %q, want null", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("empty goal content type = %q, want application/json", got)
	}
}

func TestGoalHTTPCreateDefaultsValidationConflictAndSession(t *testing.T) {
	m, _ := newServer(t)
	h := (&Server{Manager: m, Token: approvalTestToken}).Handler()
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/sessions/" + session.ID + "/goal"
	rec := modelConfigRequest(t, h, "POST", path, map[string]any{"objective": "修复所有失败测试"}, 201, "")
	created := decodeGoal(t, rec)
	defaults := storage.DefaultGoalLimits()
	if created.ID == "" || created.SessionID != session.ID || created.Status != storage.GoalStatusActive || created.Version != 1 ||
		created.MaxTurns != defaults.MaxTurns || created.MaxSeconds != defaults.MaxSeconds || created.MaxTokens != defaults.MaxTokens ||
		created.TurnsUsed != 0 || created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("created goal: %+v", created)
	}
	modelConfigRequest(t, h, "POST", path, map[string]any{"objective": "another"}, 409, "")

	exactRunes, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	modelConfigRequest(t, h, "POST", "/v1/sessions/"+exactRunes.ID+"/goal", map[string]any{"objective": strings.Repeat("目", 4000)}, 201, "")

	badBodies := []map[string]any{
		{"objective": " \n\t "},
		{"objective": strings.Repeat("目", 4001)},
		{"objective": "valid", "success_criteria": strings.Repeat("标", 4001)},
		{"objective": "valid", "max_turns": 0},
		{"objective": "valid", "max_turns": 201},
		{"objective": "valid", "max_seconds": 59},
		{"objective": "valid", "max_seconds": 86401},
		{"objective": "valid", "max_tokens": 9999},
		{"objective": "valid", "max_tokens": 50000001},
	}
	for _, body := range badBodies {
		ses, err := m.CreateSession(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		modelConfigRequest(t, h, "POST", "/v1/sessions/"+ses.ID+"/goal", body, 400, "")
	}
	modelConfigRequest(t, h, "POST", "/v1/sessions/missing/goal", map[string]any{"objective": "valid"}, 404, "")
	modelConfigRequest(t, h, "POST", path, map[string]any{"objective": "valid", "unexpected": true}, 400, "")
}

func TestGoalHTTPGetPatchAndTerminalConflict(t *testing.T) {
	m, _ := newServer(t)
	h := (&Server{Manager: m, Token: approvalTestToken}).Handler()
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/sessions/" + session.ID + "/goal"
	modelConfigRequest(t, h, "GET", "/v1/sessions/missing/goal", nil, 404, "")

	rec := modelConfigRequest(t, h, "POST", path, map[string]any{"objective": "initial"}, 201, "")
	created := decodeGoal(t, rec)
	rec = modelConfigRequest(t, h, "GET", path, nil, 200, "")
	if got := decodeGoal(t, rec); got.ID != created.ID || got.Status != storage.GoalStatusActive {
		t.Fatalf("GET goal: %+v", got)
	}

	modelConfigRequest(t, h, "PATCH", path, map[string]any{}, 400, "")
	modelConfigRequest(t, h, "PATCH", path, map[string]any{"version": created.Version + 10, "objective": "stale"}, 409, "")
	rec = modelConfigRequest(t, h, "PATCH", path, map[string]any{
		"version": created.Version, "objective": "  updated objective  ", "success_criteria": "tests pass",
		"max_turns": 9, "max_seconds": 900, "max_tokens": 100000,
	}, 200, "")
	patched := decodeGoal(t, rec)
	if patched.Version != created.Version+1 || patched.Objective != "updated objective" || patched.SuccessCriteria != "tests pass" ||
		patched.MaxTurns != 9 || patched.MaxSeconds != 900 || patched.MaxTokens != 100000 || patched.Status != storage.GoalStatusActive {
		t.Fatalf("patched goal: %+v", patched)
	}
	modelConfigRequest(t, h, "PATCH", path, map[string]any{"version": created.Version, "objective": "stale"}, 409, "")

	// Lowering a cap below recorded usage is a valid edit and does not itself
	// reclassify the goal.
	patched.TurnsUsed = 5
	used, err := m.Store.UpdateGoal(t.Context(), patched, patched.Version)
	if err != nil {
		t.Fatal(err)
	}
	rec = modelConfigRequest(t, h, "PATCH", path, map[string]any{"version": used.Version, "max_turns": 3}, 200, "")
	lowered := decodeGoal(t, rec)
	if lowered.MaxTurns != 3 || lowered.Status != storage.GoalStatusActive || lowered.TurnsUsed != 5 {
		t.Fatalf("lowered limit: %+v", lowered)
	}
	modelConfigRequest(t, h, "PATCH", "/v1/sessions/missing/goal", map[string]any{"version": 1, "objective": "x"}, 404, "")

	rec = modelConfigRequest(t, h, "DELETE", path, nil, 200, "")
	cleared := decodeGoal(t, rec)
	if cleared.Status != storage.GoalStatusCleared {
		t.Fatalf("clear before terminal patch: %+v", cleared)
	}
	modelConfigRequest(t, h, "PATCH", path, map[string]any{"version": cleared.Version, "objective": "too late"}, 409, "")
	rec = modelConfigRequest(t, h, "GET", path, nil, 200, "")
	if got := decodeGoal(t, rec); got.Status != storage.GoalStatusCleared || got.ID != cleared.ID {
		t.Fatalf("terminal fallback GET: %+v", got)
	}
}

func TestGoalHTTPPauseResumeAndClearLifecycle(t *testing.T) {
	m, _ := newServer(t)
	h := (&Server{Manager: m, Token: approvalTestToken}).Handler()
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/sessions/" + session.ID + "/goal"
	rec := modelConfigRequest(t, h, "POST", path, map[string]any{"objective": "long running objective"}, 201, "")
	created := decodeGoal(t, rec)

	rec = modelConfigRequest(t, h, "POST", path+"/pause", nil, 200, "")
	paused := decodeGoal(t, rec)
	if paused.Status != storage.GoalStatusPaused || paused.PauseReason != "" || paused.Version != created.Version+1 {
		t.Fatalf("paused goal: %+v", paused)
	}
	modelConfigRequest(t, h, "POST", path+"/pause", nil, 409, "")
	modelConfigRequest(t, h, "POST", path+"/resume", map[string]any{"version": created.Version}, 409, "")
	rec = modelConfigRequest(t, h, "POST", path+"/resume", map[string]any{"version": paused.Version}, 200, "")
	resumed := decodeGoal(t, rec)
	if resumed.Status != storage.GoalStatusActive || resumed.PauseReason != "" || resumed.Version != paused.Version+1 {
		t.Fatalf("resumed goal: %+v", resumed)
	}

	rec = modelConfigRequest(t, h, "DELETE", path, nil, 200, "")
	cleared := decodeGoal(t, rec)
	if cleared.Status != storage.GoalStatusCleared || cleared.Version != resumed.Version+1 || cleared.PauseReason != "" {
		t.Fatalf("cleared goal: %+v", cleared)
	}
	modelConfigRequest(t, h, "DELETE", path, nil, 409, "")
	rec = modelConfigRequest(t, h, "GET", path, nil, 200, "")
	if got := decodeGoal(t, rec); got.Status != storage.GoalStatusCleared || got.ID != cleared.ID {
		t.Fatalf("GET after clear: %+v", got)
	}
	rec = modelConfigRequest(t, h, "POST", path, map[string]any{"objective": "replacement"}, 201, "")
	if replacement := decodeGoal(t, rec); replacement.ID == cleared.ID || replacement.Status != storage.GoalStatusActive {
		t.Fatalf("replacement goal: %+v", replacement)
	}
}

func TestGoalHTTPClearCompleteGoal(t *testing.T) {
	m, _ := newServer(t)
	h := (&Server{Manager: m, Token: approvalTestToken}).Handler()
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/sessions/" + session.ID + "/goal"
	rec := modelConfigRequest(t, h, "POST", path, map[string]any{"objective": "finish"}, 201, "")
	created := decodeGoal(t, rec)
	created.Status = storage.GoalStatusComplete
	complete, err := m.Store.UpdateGoal(t.Context(), created, created.Version)
	if err != nil {
		t.Fatal(err)
	}
	rec = modelConfigRequest(t, h, "DELETE", path, nil, 200, "")
	cleared := decodeGoal(t, rec)
	if cleared.ID != complete.ID || cleared.Status != storage.GoalStatusCleared || cleared.Version != complete.Version+1 {
		t.Fatalf("cleared complete goal: %+v", cleared)
	}
}

func TestGoalHTTPBudgetLimitedResumeRequiresRaisedLimits(t *testing.T) {
	m, _ := newServer(t)
	h := (&Server{Manager: m, Token: approvalTestToken}).Handler()
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/sessions/" + session.ID + "/goal"
	rec := modelConfigRequest(t, h, "POST", path, map[string]any{"objective": "use the budget"}, 201, "")
	created := decodeGoal(t, rec)
	created.Status = storage.GoalStatusBudgetLimited
	created.TurnsUsed = created.MaxTurns
	limited, err := m.Store.UpdateGoal(t.Context(), created, created.Version)
	if err != nil {
		t.Fatal(err)
	}
	modelConfigRequest(t, h, "POST", path+"/resume", map[string]any{"version": limited.Version}, 409, "")
	rec = modelConfigRequest(t, h, "PATCH", path, map[string]any{"version": limited.Version, "max_turns": limited.MaxTurns + 1}, 200, "")
	raised := decodeGoal(t, rec)
	if raised.Status != storage.GoalStatusBudgetLimited {
		t.Fatalf("raising a limit must not resume implicitly: %+v", raised)
	}
	rec = modelConfigRequest(t, h, "POST", path+"/resume", map[string]any{"version": raised.Version}, 200, "")
	if resumed := decodeGoal(t, rec); resumed.Status != storage.GoalStatusActive {
		t.Fatalf("resumed after raising limits: %+v", resumed)
	}
}

func TestGoalHTTPUnknownSessionIsNotFound(t *testing.T) {
	m, _ := newServer(t)
	h := (&Server{Manager: m, Token: approvalTestToken}).Handler()
	path := "/v1/sessions/missing/goal"
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{"GET", path, nil},
		{"POST", path, map[string]any{"objective": "x"}},
		{"PATCH", path, map[string]any{"version": 1}},
		{"POST", path + "/pause", nil},
		{"POST", path + "/resume", nil},
		{"DELETE", path, nil},
	} {
		modelConfigRequest(t, h, tc.method, tc.path, tc.body, 404, "")
	}
}
