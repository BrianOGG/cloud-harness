package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestGoalVerifierRejectsContradictoryCompletion(t *testing.T) {
	if _, err := parseGoalVerifierOutput(`{"verdict":"met","reason":"saved","missing":["confirmation"]}`); err == nil {
		t.Fatal("met verdict retained a missing criterion")
	}
	if _, err := parseGoalVerifierOutput(`{"verdict":"met","reason":"saved","missing":[]}`); err != nil {
		t.Fatal(err)
	}
	if acceptGoalCompletion(storage.GoalRun{ReportStatus: "complete", ReportSummary: "saved", ReportEvidence: []storage.GoalEvidenceItem{{}}, Verdict: "met", VerdictMissing: []string{"confirmation"}}) {
		t.Fatal("state machine accepted a stored contradictory verdict")
	}
}

func TestMemoryReflectionUsesFastProviderAndRecordsNoopUsage(t *testing.T) {
	m, db, run := cp1SummaryBudgetRun(t, 4)
	m.Model = "default-model"
	actualModel := ""
	fast := providerFunc(func(_ context.Context, req provider.Request) (domain.ModelResponse, error) {
		actualModel = req.Model
		return withUsage(textOnly(`{"operations":[]}`), 17, 4, 0), nil
	})
	m.ProviderResolver = func(id string) (provider.Provider, error) {
		if id != "reflector" {
			t.Fatalf("unexpected provider %s", id)
		}
		return fast, nil
	}
	m.SetModelRouting(config.ModelRouting{
		ModelProfiles: map[string]config.ModelProfile{"compact": {Model: "fast-model", ProviderID: "reflector"}},
		ModelRoles:    config.ModelRoles{Fast: "compact"},
	})
	routed, err := m.withModelRouting(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	prov, name, prepaid, err := m.resolveReflector(routed, run.ID)
	if err != nil || name != "fast-model" || !prepaid {
		t.Fatalf("routing=%s prepaid=%v err=%v", name, prepaid, err)
	}
	m.reflectTurnMemories(routed, prov, name, prepaid, run, "sample input", strings.Repeat("answer ", 20))
	stored, err := db.GetRun(t.Context(), run.ID)
	if err != nil || actualModel != "fast-model" || stored.Budget.UsedModelCalls != 2 ||
		stored.Budget.UsedInputTokens-run.Budget.UsedInputTokens != 17 || stored.Budget.UsedOutputTokens-run.Budget.UsedOutputTokens != 4 {
		t.Fatalf("model=%s usage=%+v err=%v", actualModel, stored.Budget, err)
	}
}

// A scheduler verifying a finished goal has no run-scoped provider in its
// context. Its synthetic request must use the provider pinned by execution.
func TestGoalVerificationRestoresPinnedExecutor(t *testing.T) {
	m, db, run := cp1SummaryBudgetRun(t, 4)
	ctx := t.Context()
	run.FinalAnswer = "synthetic result"
	if err := db.SaveCheckpoint(ctx, run.ID, run.Version+1, []byte(`{"execution_model":"same-name","execution_provider_id":"pinned","sensitive_read":true}`), m.now()); err != nil {
		t.Fatal(err)
	}
	resolved, called := false, false
	m.Provider = providerFunc(func(context.Context, provider.Request) (domain.ModelResponse, error) {
		t.Fatal("goal verifier used default provider instead of its pinned provider")
		return domain.ModelResponse{}, nil
	})
	m.ProviderResolver = func(id string) (provider.Provider, error) {
		if id != "pinned" {
			t.Fatalf("unexpected provider ID %s", id)
		}
		resolved = true
		return providerFunc(func(_ context.Context, req provider.Request) (domain.ModelResponse, error) {
			if req.Model != "same-name" {
				t.Fatalf("model = %s", req.Model)
			}
			called = true
			return textOnly(`{"verdict":"met","reason":"complete","missing":[]}`), nil
		}), nil
	}
	verdict, _, _, err := m.verifyGoalCompletion(ctx, storage.Goal{MaxTokens: 10000}, storage.GoalRun{}, run)
	if err != nil || !resolved || !called || verdict.Verdict != "met" {
		t.Fatalf("verdict=%+v resolved=%t called=%t err=%v", verdict, resolved, called, err)
	}
}
