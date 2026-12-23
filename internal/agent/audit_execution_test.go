package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/hooks"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
)

type auditBudgetNodes struct {
	storage.Store
	runs map[string]storage.Run
}

func (s auditBudgetNodes) GetRun(_ context.Context, id string) (storage.Run, error) {
	return s.runs[id], nil
}

func (s auditBudgetNodes) GoalRunForRun(context.Context, string) (storage.GoalRun, bool, error) {
	return storage.GoalRun{}, false, nil
}

func TestChildModelChecksTheOriginalParentDeadline(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	parent := storage.Run{ID: "parent", Status: domain.RunRunning, CreatedAt: base, Budget: domain.DefaultBudget()}
	parent.Budget.MaxDurationSec = 10
	child := storage.Run{ID: "child", ParentRunID: parent.ID, Status: domain.RunRunning,
		CreatedAt: base.Add(8 * time.Second), Budget: nestedBudget(parent.Budget, 2, 2)}
	runs := map[string]storage.Run{parent.ID: parent, child.ID: child}
	m := &Manager{Store: auditBudgetNodes{runs: runs}, Now: func() time.Time { return base.Add(11 * time.Second) }}
	p := &m5Provider{}
	_, err := m.completeRunModel(t.Context(), child.ID, p, provider.Request{})
	if err == nil || !isDurationBudgetErr(err) || asDomain(err).Ref != parent.ID {
		t.Fatalf("child preflight error = %v", err)
	}
	if n, _ := p.stats(); n != 0 {
		t.Fatalf("child started %d calls after parent expiry", n)
	}
}

func TestLimitedParentUsesSerialDelegation(t *testing.T) {
	p := storage.Run{ID: "parent", Budget: domain.DefaultBudget()}
	for _, withTokens := range []bool{true, false} {
		p.Budget.MaxTokens, p.Budget.MaxCostUSD = 0, 0
		if withTokens {
			p.Budget.MaxTokens = 20
		} else {
			p.Budget.MaxCostUSD = 0.25
		}
		m := &Manager{Store: auditBudgetNodes{runs: map[string]storage.Run{p.ID: p}}}
		if m.concurrentDelegatesEligible(t.Context(), p, &domain.Batch{}, &loopState{}) {
			t.Fatal("delegates would share the same live spend balance")
		}
	}
}

func TestRejectedStopDoesNotCommitDerivedAnswerMemory(t *testing.T) {
	for _, finishTool := range []bool{false, true} {
		t.Run(map[bool]string{true: "finish_turn", false: "text"}[finishTool], func(t *testing.T) {
			isolatedPolicyConfig(t)
			const rejected = "notrecordedfinalvalue"
			resp := textOnly(rejected)
			if finishTool {
				resp = toolResp(domain.ToolCall{ProviderCallID: "finish", Name: domain.ToolFinishTurn,
					Arguments: json.RawMessage(`{"final_answer":"notrecordedfinalvalue","turn_summary":"notrecordedfinalvalue","memory_delta":[{"op":"ADD","fact":"notrecordedfinalvalue"}]}`)})
			}
			m, db, workspace := testManager(t, &mockprovider.Mock{Responses: []domain.ModelResponse{resp}})
			putAgentHooks(t, workspace, map[hooks.Point][]hooks.Action{hooks.Stop: {{Type: "command", Command: "exit 2"}}}, false)
			s, err := m.CreateSession(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			r, err := m.RunMessage(t.Context(), s.ID, "ordinary input")
			if err != nil || r.Status != domain.RunFailed || r.FinalAnswer != "" {
				t.Fatalf("run=%+v err=%v", r, err)
			}
			jobs, err := db.ListOpenSummaryJobs(t.Context(), s.ID)
			if err != nil || len(jobs) != 0 {
				t.Fatalf("rejected answer created jobs: %v %v", jobs, err)
			}
			memory, version, err := db.LatestMemory(t.Context(), s.ID)
			if err != nil || version != 0 || strings.Contains(memory, rejected) {
				t.Fatalf("rejected answer retained in memory v%d: %v", version, err)
			}
			if hits, err := db.SearchHistory(t.Context(), s.ID, rejected, 10); err != nil || len(hits) != 0 {
				t.Fatalf("rejected answer indexed: %v %v", hits, err)
			}
			page, err := db.ListMessages(t.Context(), s.ID, nil, 40)
			if err != nil {
				t.Fatal(err)
			}
			for _, msg := range page.Messages {
				if strings.Contains(msg.Content, rejected) {
					t.Fatalf("rejected answer in chat projection: %+v", msg)
				}
			}
		})
	}
}

func TestChargeIOErrorIsNotAWaitForBudget(t *testing.T) {
	m, db, _ := testManager(t, &mockprovider.Mock{})
	m.SkipPlanner = true
	m.Store = cp1SummaryChargeFailureStore{Store: db, failure: errors.New("ledger cannot be read")}
	s, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r, err := m.RunMessage(t.Context(), s.ID, "ordinary input")
	if err != nil || r.Status != domain.RunFailed || r.WaitReason != "" || r.Error == nil || !strings.Contains(r.Error.Message, "ledger cannot be read") {
		t.Fatalf("run=%+v err=%v", r, err)
	}
}

func TestCancelProjectsOneTerminalEventAndMessage(t *testing.T) {
	resp := toolResp(domain.ToolCall{ProviderCallID: "ask", Name: domain.ToolAskUser, Arguments: json.RawMessage(`{"question":"Which one?"}`)})
	m, db, _ := testManager(t, &mockprovider.Mock{Responses: []domain.ModelResponse{resp}})
	s, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r, err := m.RunMessage(t.Context(), s.ID, "ordinary input")
	if err != nil || r.Status != domain.RunWaiting {
		t.Fatalf("initial run=%+v err=%v", r, err)
	}
	for range 2 {
		cancelled, err := m.Cancel(t.Context(), r.ID)
		if err != nil || cancelled.Status != domain.RunCancelled {
			t.Fatalf("cancelled=%+v err=%v", cancelled, err)
		}
	}
	events, err := db.ListEvents(t.Context(), r.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	for _, ev := range events {
		if ev.Type == "run.cancelled" {
			count++
		}
	}
	page, err := db.ListMessages(t.Context(), s.ID, nil, 40)
	if err != nil {
		t.Fatal(err)
	}
	var statuses int
	for _, msg := range page.Messages {
		if msg.Kind == "run_status" && msg.Event == "run.cancelled" {
			statuses++
		}
	}
	if count != 1 || statuses != 1 {
		t.Fatalf("cancel events=%d status messages=%d", count, statuses)
	}
}
