package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
)

func TestDefaultChildBudgetIsPracticalAndCapped(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "delegate", Name: domain.ToolDelegateTask, Arguments: json.RawMessage(`{"goal":"child task","allowed_tools":["read_file"]}`)}),
		textOnly("child done"),
		textOnly("parent done"),
	}}
	m, db, _ := testManager(t, mock)
	m.SkipPlanner, m.DisableSnapshots = true, true
	m.UseBudget = true
	m.InitialBudget = domain.DefaultBudget()
	m.InitialBudget.MaxModelCalls = 20
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(ctx, session.ID, "delegate")
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	runs, err := db.ListRuns(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, child := range runs {
		if child.ParentRunID == run.ID {
			if child.Budget.MaxModelCalls != defaultChildMaxModelCalls {
				t.Fatalf("child budget=%+v", child.Budget)
			}
			return
		}
	}
	t.Fatal("child run missing")
}

func TestDefaultChildBudgetRejectsOneCallParentRemainder(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "delegate", Name: domain.ToolDelegateTask, Arguments: json.RawMessage(`{"goal":"child task","allowed_tools":["read_file"]}`)}),
		textOnly("parent recovered"),
	}}
	m, db, _ := testManager(t, mock)
	m.SkipPlanner, m.DisableSnapshots = true, true
	m.UseBudget = true
	m.InitialBudget = domain.DefaultBudget()
	m.InitialBudget.MaxModelCalls = 2
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(ctx, session.ID, "delegate")
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	runs, err := db.ListRuns(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("child was created with an unusable budget: %+v", runs)
	}
	batches, err := db.LoadBatches(ctx, run.ID)
	if err != nil || len(batches) == 0 || len(batches[0].Invocations) == 0 {
		t.Fatalf("batches=%+v err=%v", batches, err)
	}
	result := batches[0].Invocations[0].Result
	if result == nil || result.Error == nil || result.Error.Code != domain.CodeBudget {
		t.Fatalf("delegate result=%+v", result)
	}
}
