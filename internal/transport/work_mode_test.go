package transport

import (
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
)

func TestWorkModePreferencesAPI(t *testing.T) {
	m, h := newServer(t)
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/sessions/" + session.ID + "/preferences"
	rec := modelConfigRequest(t, h, "GET", path, nil, 200, "")
	if got := readComposerResponse[map[string]string](t, rec)["work_mode"]; got != "normal" {
		t.Fatalf("default work_mode=%q", got)
	}
	modelConfigRequest(t, h, "PUT", path, map[string]any{"approval_mode": "safe", "model_id": "default", "work_mode": "plan"}, 200, "")
	prefs, err := m.Store.GetSessionPreferences(t.Context(), session.ID)
	if err != nil || prefs.WorkMode != "plan" {
		t.Fatalf("stored preferences %+v %v", prefs, err)
	}
	// Older clients omit work_mode; the stored value must survive that update.
	modelConfigRequest(t, h, "PUT", path, map[string]any{"approval_mode": "workspace-write", "model_id": "default"}, 200, "")
	prefs, err = m.Store.GetSessionPreferences(t.Context(), session.ID)
	if err != nil || prefs.WorkMode != "plan" || prefs.ApprovalMode != "workspace-write" {
		t.Fatalf("omitted work_mode reset preferences %+v %v", prefs, err)
	}
	modelConfigRequest(t, h, "PUT", path, map[string]any{"approval_mode": "safe", "model_id": "default", "work_mode": "goal"}, 400, "")
}

func TestPersistedPlanModeRunsAndImplementReset(t *testing.T) {
	m, h := newServer(t)
	m.SkipPlanner, m.DisableSnapshots = true, true
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Store.SaveSessionPreferences(t.Context(), storage.SessionPreferences{SessionID: session.ID, ApprovalMode: "ask", ModelID: "default", WorkMode: "plan"}); err != nil {
		t.Fatal(err)
	}
	base := "/v1/sessions/" + session.ID + "/runs?wait=1"
	post := func(body any, status int) view {
		t.Helper()
		return readComposerResponse[view](t, modelConfigRequest(t, h, "POST", base, body, status, ""))
	}
	plain := post(map[string]any{"message": "make a plan"}, 201)
	if !plain.PlanMode {
		t.Fatalf("stored plan mode did not produce a plan run: %+v", plain)
	}
	explicitFalse := post(map[string]any{"message": "still plan", "plan": false}, 201)
	if !explicitFalse.PlanMode {
		t.Fatal("explicit plan:false overrode the persisted session mode")
	}
	impl := post(map[string]any{"plan_run_id": plain.ID}, 201)
	if impl.PlanMode || impl.PlanSourceRunID != plain.ID {
		t.Fatalf("implementation run: %+v", impl)
	}
	prefs, err := m.Store.GetSessionPreferences(t.Context(), session.ID)
	if err != nil || prefs.WorkMode != "normal" {
		t.Fatalf("implementation did not reset work mode: %+v %v", prefs, err)
	}
	modelConfigRequest(t, h, "POST", base, map[string]any{"plan": true, "plan_run_id": plain.ID}, 400, "")
	if len(m.Provider.(*mockprovider.Mock).Requests) == 0 {
		t.Fatal("mock provider saw no requests")
	}
}

func TestPersistedPlanConflictsWithActiveGoal(t *testing.T) {
	m, h := newServer(t)
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Store.SaveSessionPreferences(t.Context(), storage.SessionPreferences{SessionID: session.ID, ApprovalMode: "ask", ModelID: "default", WorkMode: "plan"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Store.CreateGoal(t.Context(), storage.Goal{ID: domain.NewID("goal_"), SessionID: session.ID, Objective: "finish", Status: storage.GoalStatusActive, MaxTurns: 3, MaxSeconds: 60, MaxTokens: 10000}); err != nil {
		t.Fatal(err)
	}
	rec := modelConfigRequest(t, h, "POST", "/v1/sessions/"+session.ID+"/runs", map[string]any{"message": "hello"}, 409, "")
	if got := rec.Body.String(); got == "" || !strings.Contains(got, "目标进行中，不能进入计划模式；请先暂停目标") {
		t.Fatalf("409 body missing goal conflict: %s", got)
	}
}

func TestGoalContinuationNeverInheritsPersistedPlan(t *testing.T) {
	m, _ := newServer(t)
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Store.SaveSessionPreferences(t.Context(), storage.SessionPreferences{SessionID: session.ID, ApprovalMode: "ask", ModelID: "default", WorkMode: "plan"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Store.CreateGoal(t.Context(), storage.Goal{ID: domain.NewID("goal_"), SessionID: session.ID, Objective: "finish", Status: storage.GoalStatusActive, MaxTurns: 3, MaxSeconds: 60, MaxTokens: 10000}); err != nil {
		t.Fatal(err)
	}
	s := &Server{Manager: m}
	_, opts, err := s.prepareRunRequest(t.Context(), session.ID, runRequest{Message: "continue", disablePersistedPlan: true})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Plan {
		t.Fatal("goal continuation inherited plan mode")
	}
}
