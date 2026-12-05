package agent

import (
	"context"
	"encoding/json"
	"errors"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

type m5Provider struct {
	mu        sync.Mutex
	responses []domain.ModelResponse
	calls     int
	active    int
	maxActive int
	hook      func(int, provider.Request)
}

func (p *m5Provider) Name() string { return "m5" }

func (p *m5Provider) Complete(ctx context.Context, req provider.Request) (domain.ModelResponse, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.active++
	if p.active > p.maxActive {
		p.maxActive = p.active
	}
	index := call - 1
	var resp domain.ModelResponse
	if index < len(p.responses) {
		resp = p.responses[index]
	} else {
		resp = textOnly("m5-extra-response")
	}
	hook := p.hook
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.active--
		p.mu.Unlock()
	}()
	if hook != nil {
		hook(call, req)
	}
	return resp, ctx.Err()
}

func (p *m5Provider) stats() (calls, maxActive int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls, p.maxActive
}

type m5FailCompletionStore struct {
	storage.Store
	fail bool
}

func (s *m5FailCompletionStore) CompleteChildInvocation(ctx context.Context, childRunID string, inv domain.Invocation, ev storage.Event) error {
	if s.fail {
		return errors.New("injected child completion commit failure")
	}
	return s.Store.CompleteChildInvocation(ctx, childRunID, inv, ev)
}

type m5RouteProvider struct {
	mu    sync.Mutex
	calls int
	fn    func(int, provider.Request) (domain.ModelResponse, error)
}

func (p *m5RouteProvider) Name() string { return "m5-route" }

func (p *m5RouteProvider) Complete(ctx context.Context, req provider.Request) (domain.ModelResponse, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.mu.Unlock()
	return p.fn(call, req)
}

func m5Manager(t *testing.T, p provider.Provider) (*Manager, *sqlite.DB, string) {
	t.Helper()
	m, db, root := testManager(t, &mockprovider.Mock{})
	m.Provider = p
	m.DisableSnapshots = true
	return m, db, root
}

func m5WaitRun(t *testing.T, db *sqlite.DB, runID string, status domain.RunStatus, reason domain.WaitReason) storage.Run {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		run, err := db.GetRun(context.Background(), runID)
		if err != nil {
			t.Fatal(err)
		}
		if run.Status == status && (reason == domain.WaitNone || run.WaitReason == reason) {
			return run
		}
		time.Sleep(5 * time.Millisecond)
	}
	run, _ := db.GetRun(context.Background(), runID)
	t.Fatalf("run %s did not reach %s/%s: %+v", runID, status, reason, run)
	return storage.Run{}
}

func m5EventCount(db *sqlite.DB, runID, eventType string) int {
	events, err := db.ListEvents(context.Background(), runID, 0)
	if err != nil {
		return 0
	}
	count := 0
	for _, event := range events {
		if event.Type == eventType {
			count++
		}
	}
	return count
}

func m5ParentBatch(t *testing.T, db *sqlite.DB, parentID string) storage.StoredBatch {
	t.Helper()
	batches, err := db.LoadBatches(context.Background(), parentID)
	if err != nil || len(batches) == 0 {
		t.Fatalf("parent batches = %+v, %v", batches, err)
	}
	return batches[len(batches)-1]
}

func m5Children(t *testing.T, db *sqlite.DB, parent storage.Run) []storage.Run {
	t.Helper()
	runs, err := db.ListRuns(context.Background(), parent.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	var children []storage.Run
	for _, run := range runs {
		if run.ParentRunID == parent.ID {
			children = append(children, run)
		}
	}
	return children
}

func m5ChildForInvocation(t *testing.T, db *sqlite.DB, parent storage.Run, invocationID string) storage.Run {
	t.Helper()
	for _, child := range m5Children(t, db, parent) {
		if child.ParentInvocationID == invocationID {
			return child
		}
	}
	t.Fatalf("no child for parent invocation %s", invocationID)
	return storage.Run{}
}

func m5DelegateArgs(goal string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"goal": goal, "max_model_calls": 4, "max_tool_calls": 4})
	return raw
}

func TestM5ChildApprovalResumesInPlaceAndWakesParentOnce(t *testing.T) {
	ctx := context.Background()
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("approval child")}),
		toolResp(domain.ToolCall{ProviderCallID: "cw1", Name: "write_file", Arguments: json.RawMessage(`{"path":"approved.txt","content":"approved"}`)}),
		textOnly("child-approved"),
		textOnly("parent-approved"),
	}}
	m, db, root := m5Manager(t, prov)
	m.Grants = []domain.Grant{{Tool: "write_file", Op: "call", ResourceScope: root, State: "active", Subject: "test"}}
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := m.RunMessage(ctx, session.ID, "delegate approval")
	if err != nil || parent.Status != domain.RunWaiting || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	if len(batch.Invocations) != 1 || batch.Invocations[0].Status != domain.InvRunning || batch.Invocations[0].Result != nil {
		t.Fatalf("parent delegate was completed while child waited: %+v", batch.Invocations)
	}
	child := m5ChildForInvocation(t, db, parent, batch.Invocations[0].ID)
	if child.Status != domain.RunWaiting || child.WaitReason != domain.WaitApproval {
		t.Fatalf("child = %+v", child)
	}
	approvals, err := db.ListApprovals(ctx, child.ID)
	if err != nil || len(approvals) != 1 || approvals[0].State != "pending" {
		t.Fatalf("child approvals = %+v, %v", approvals, err)
	}
	resumed, err := m.Resume(ctx, child.ID, ResumeInput{Decision: "approve"})
	if err != nil || resumed.ID != child.ID || resumed.Status != domain.RunCompleted {
		t.Fatalf("child resume = %+v, %v", resumed, err)
	}
	finished := m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	if finished.FinalAnswer != "parent-approved" {
		t.Fatalf("parent answer = %q", finished.FinalAnswer)
	}
	batch = m5ParentBatch(t, db, parent.ID)
	inv := batch.Invocations[0]
	if inv.Status != domain.InvSucceeded || inv.Result == nil || !strings.Contains(string(inv.Result.Data), "child-approved") {
		t.Fatalf("parent delegate result = %+v", inv)
	}
	if got := m5EventCount(db, parent.ID, "run.resumed"); got != 1 {
		t.Fatalf("parent resumed %d times", got)
	}
	if got := m5EventCount(db, parent.ID, "child.done"); got != 1 {
		t.Fatalf("child_done events = %d", got)
	}
	if data, err := os.ReadFile(filepath.Join(root, "approved.txt")); err != nil || string(data) != "approved" {
		t.Fatalf("approved write = %q, %v", data, err)
	}
}

func TestM5ChildUserAnswerResumesInPlace(t *testing.T) {
	ctx := context.Background()
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("question child")}),
		toolResp(domain.ToolCall{ProviderCallID: "q1", Name: domain.ToolAskUser, Arguments: json.RawMessage(`{"question":"which option?"}`)}),
		textOnly("child-answered"),
		textOnly("parent-answered"),
	}}
	m, db, _ := m5Manager(t, prov)
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "delegate question")
	if err != nil || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	child := m5ChildForInvocation(t, db, parent, batch.Invocations[0].ID)
	if child.Status != domain.RunWaiting || child.WaitReason != domain.WaitUser {
		t.Fatalf("child = %+v", child)
	}
	resumed, err := m.Resume(ctx, child.ID, ResumeInput{Answer: "option B"})
	if err != nil || resumed.ID != child.ID || resumed.Status != domain.RunCompleted {
		t.Fatalf("child resume = %+v, %v", resumed, err)
	}
	finished := m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	if finished.FinalAnswer != "parent-answered" || m5EventCount(db, parent.ID, "run.resumed") != 1 {
		t.Fatalf("parent = %+v", finished)
	}
}

func TestM5ChildBudgetResumeKeepsCheckpointAndParentLink(t *testing.T) {
	ctx := context.Background()
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: json.RawMessage(`{"goal":"budget child","max_model_calls":1,"max_tool_calls":4}`)}),
		toolResp(domain.ToolCall{ProviderCallID: "cr1", Name: "read_file", Arguments: json.RawMessage(`{"path":"note.txt"}`)}),
		textOnly("child-budget-resumed"),
		textOnly("parent-budget-resumed"),
	}}
	m, db, root := m5Manager(t, prov)
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("note"), 0o644); err != nil {
		t.Fatal(err)
	}
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "delegate budget")
	if err != nil || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	child := m5ChildForInvocation(t, db, parent, batch.Invocations[0].ID)
	if child.Status != domain.RunWaiting || child.WaitReason != domain.WaitBudget {
		t.Fatalf("child = %+v", child)
	}
	before, err := db.LatestCheckpoint(ctx, child.ID)
	if err != nil || len(before) == 0 {
		t.Fatalf("child checkpoint = %q, %v", before, err)
	}
	resumed, err := m.Resume(ctx, child.ID, ResumeInput{ExtraModelCalls: 1})
	if err != nil || resumed.ID != child.ID || resumed.Status != domain.RunCompleted {
		t.Fatalf("child resume = %+v, %v", resumed, err)
	}
	m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	after, err := db.GetRun(ctx, child.ID)
	if err != nil || after.ID != child.ID || after.Budget.MaxModelCalls != 2 || after.Budget.UsedModelCalls != 2 {
		t.Fatalf("child after budget resume = %+v, %v", after, err)
	}
}

func TestM5ChildReconciliationDoesNotReplayUnknownTool(t *testing.T) {
	ctx := context.Background()
	var calls int
	prov := &m5RouteProvider{fn: func(call int, _ provider.Request) (domain.ModelResponse, error) {
		switch call {
		case 1:
			return toolResp(domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: json.RawMessage(`{"goal":"reconcile child","allowed_tools":["uncertain"],"max_model_calls":4,"max_tool_calls":4}`)}), nil
		case 2:
			return toolResp(domain.ToolCall{ProviderCallID: "cu1", Name: "uncertain", Arguments: json.RawMessage(`{}`)}), nil
		case 3:
			return textOnly("child-reconciled"), nil
		default:
			return textOnly("parent-reconciled"), nil
		}
	}}
	m, db, _ := m5Manager(t, prov)
	if err := m.Broker.Register(tools.Spec{
		Name: "uncertain", Description: "uncertain outcome", Readonly: true, Idempotent: false, SideEffectClass: "none",
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			calls++
			return nil, domain.ErrUncertainOutcome
		},
	}); err != nil {
		t.Fatal(err)
	}
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "delegate reconciliation")
	if err != nil || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	child := m5ChildForInvocation(t, db, parent, batch.Invocations[0].ID)
	if child.Status != domain.RunWaiting || child.WaitReason != domain.WaitReconciliation {
		t.Fatalf("child = %+v", child)
	}
	resumed, err := m.Resume(ctx, child.ID, ResumeInput{Decision: "reconcile_success"})
	if err != nil || resumed.Status != domain.RunCompleted {
		t.Fatalf("child reconcile = %+v, %v", resumed, err)
	}
	m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	if calls != 1 {
		t.Fatalf("UNKNOWN tool executed %d times", calls)
	}
	childBatches, _ := db.LoadBatches(ctx, child.ID)
	if childBatches[0].Invocations[0].Status != domain.InvSucceeded {
		t.Fatalf("reconciled invocation = %+v", childBatches[0].Invocations[0])
	}
}

func TestM5ChildCanWaitAgainWithoutRewakingParent(t *testing.T) {
	ctx := context.Background()
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: json.RawMessage(`{"goal":"two waits","allowed_tools":["write_file"],"max_model_calls":4,"max_tool_calls":4}`)}),
		toolResp(domain.ToolCall{ProviderCallID: "q1", Name: domain.ToolAskUser, Arguments: json.RawMessage(`{"question":"first wait"}`)}),
		toolResp(domain.ToolCall{ProviderCallID: "w1", Name: "write_file", Arguments: json.RawMessage(`{"path":"two-waits.txt","content":"ok"}`)}),
		textOnly("child-two-waits-done"),
		textOnly("parent-two-waits-done"),
	}}
	m, db, _ := m5Manager(t, prov)
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "delegate two waits")
	if err != nil || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	child := m5ChildForInvocation(t, db, parent, batch.Invocations[0].ID)
	answered, err := m.Resume(ctx, child.ID, ResumeInput{Answer: "continue"})
	if err != nil || answered.ID != child.ID || answered.Status != domain.RunWaiting || answered.WaitReason != domain.WaitApproval {
		t.Fatalf("second child wait = %+v, %v", answered, err)
	}
	waitingParent, _ := db.GetRun(ctx, parent.ID)
	if waitingParent.Status != domain.RunWaiting || waitingParent.WaitReason != domain.WaitChild {
		t.Fatalf("parent left CHILD wait during second child wait: %+v", waitingParent)
	}
	batch = m5ParentBatch(t, db, parent.ID)
	if batch.Invocations[0].Status != domain.InvRunning || m5EventCount(db, parent.ID, "run.resumed") != 0 {
		t.Fatalf("parent woke before second child wait resolved: %+v", batch.Invocations)
	}
	approved, err := m.Resume(ctx, child.ID, ResumeInput{Decision: "approve"})
	if err != nil || approved.ID != child.ID || approved.Status != domain.RunCompleted {
		t.Fatalf("child final resume = %+v, %v", approved, err)
	}
	finished := m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	if finished.FinalAnswer != "parent-two-waits-done" || m5EventCount(db, parent.ID, "run.resumed") != 1 {
		t.Fatalf("parent after repeated child waits = %+v", finished)
	}
}

func TestM5ChildFailureAfterQuestionWakesParentWithResult(t *testing.T) {
	ctx := context.Background()
	prov := &m5RouteProvider{fn: func(call int, _ provider.Request) (domain.ModelResponse, error) {
		switch call {
		case 1:
			return toolResp(domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("failing child")}), nil
		case 2:
			return toolResp(domain.ToolCall{ProviderCallID: "q1", Name: domain.ToolAskUser, Arguments: json.RawMessage(`{"question":"continue?"}`)}), nil
		case 3:
			return domain.ModelResponse{}, errors.New("child provider failed")
		default:
			return textOnly("parent-saw-child-failure"), nil
		}
	}}
	m, db, _ := m5Manager(t, prov)
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "delegate failure")
	if err != nil || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	child := m5ChildForInvocation(t, db, parent, batch.Invocations[0].ID)
	resumed, err := m.Resume(ctx, child.ID, ResumeInput{Answer: "continue"})
	if err != nil || resumed.Status != domain.RunFailed {
		t.Fatalf("child failure = %+v, %v", resumed, err)
	}
	finished := m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	if finished.FinalAnswer != "parent-saw-child-failure" {
		t.Fatalf("parent = %+v", finished)
	}
	batch = m5ParentBatch(t, db, parent.ID)
	data := string(batch.Invocations[0].Result.Data)
	if !strings.Contains(data, `"status":"FAILED"`) || !strings.Contains(data, `"success":false`) {
		t.Fatalf("parent did not receive child failure: %s", data)
	}
}

func TestM5ParentCancelCancelsWaitingChildAndInvocation(t *testing.T) {
	ctx := context.Background()
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("cancel child")}),
		toolResp(domain.ToolCall{ProviderCallID: "q1", Name: domain.ToolAskUser, Arguments: json.RawMessage(`{"question":"wait forever"}`)}),
	}}
	m, db, _ := m5Manager(t, prov)
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "delegate cancel")
	if err != nil || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	child := m5ChildForInvocation(t, db, parent, batch.Invocations[0].ID)
	cancelled, err := m.Cancel(ctx, parent.ID)
	if err != nil || cancelled.Status != domain.RunCancelled {
		t.Fatalf("parent cancel = %+v, %v", cancelled, err)
	}
	child, err = db.GetRun(ctx, child.ID)
	if err != nil || child.Status != domain.RunCancelled {
		t.Fatalf("child cancel = %+v, %v", child, err)
	}
	batch = m5ParentBatch(t, db, parent.ID)
	if batch.Invocations[0].Status != domain.InvCancelled {
		t.Fatalf("parent delegate = %+v", batch.Invocations[0])
	}
	if got := m5EventCount(db, parent.ID, "run.resumed"); got != 0 {
		t.Fatalf("cancelled parent resumed %d times", got)
	}
}

func TestM5ExpiredChildUnknownRecoversWithoutReplayingSideEffect(t *testing.T) {
	ctx := context.Background()
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: json.RawMessage(`{"goal":"unknown child","allowed_tools":["write_file"],"max_model_calls":4,"max_tool_calls":4}`)}),
		toolResp(domain.ToolCall{ProviderCallID: "w1", Name: "write_file", Arguments: json.RawMessage(`{"path":"must-not-exist.txt","content":"unsafe"}`)}),
		textOnly("child-unknown-resolved"),
		textOnly("parent-unknown-resolved"),
	}}
	m, db, root := m5Manager(t, prov)
	m.CrashOnTool = "write_file"
	m.Grants = []domain.Grant{{Tool: "write_file", Op: "call", ResourceScope: root, State: "active", Subject: "test"}}
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "delegate unknown")
	if err != nil || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	child := m5ChildForInvocation(t, db, parent, batch.Invocations[0].ID)
	if child.Status != domain.RunRunning {
		t.Fatalf("crashed child should remain RUNNING for expiry recovery: %+v", child)
	}
	if _, err := m.RecoverExpired(ctx); err != nil {
		t.Fatal(err)
	}
	child, err = db.GetRun(ctx, child.ID)
	if err != nil || child.Status != domain.RunWaiting || child.WaitReason != domain.WaitReconciliation {
		t.Fatalf("recovered child = %+v, %v", child, err)
	}
	childBatches, _ := db.LoadBatches(ctx, child.ID)
	if childBatches[0].Invocations[0].Status != domain.InvUnknown {
		t.Fatalf("crashed invocation was not UNKNOWN: %+v", childBatches[0].Invocations[0])
	}
	if _, err := os.Stat(filepath.Join(root, "must-not-exist.txt")); !os.IsNotExist(err) {
		t.Fatalf("UNKNOWN side effect was replayed: %v", err)
	}
	resumed, err := m.Resume(ctx, child.ID, ResumeInput{Decision: "reconcile_fail"})
	if err != nil || resumed.Status != domain.RunCompleted {
		t.Fatalf("child reconciliation = %+v, %v", resumed, err)
	}
	m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	childBatches, _ = db.LoadBatches(ctx, child.ID)
	if childBatches[0].Invocations[0].Status != domain.InvFailed {
		t.Fatalf("reconciled invocation = %+v", childBatches[0].Invocations[0])
	}
	if _, err := os.Stat(filepath.Join(root, "must-not-exist.txt")); !os.IsNotExist(err) {
		t.Fatalf("reconciliation replayed the side effect: %v", err)
	}
}

func TestM5RecoverExpiredCompletesChildLinkAndWakesParent(t *testing.T) {
	ctx := context.Background()
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("restart child")}),
		toolResp(domain.ToolCall{ProviderCallID: "q1", Name: domain.ToolAskUser, Arguments: json.RawMessage(`{"question":"restart?"}`)}),
		textOnly("child-before-restart"),
		textOnly("parent-after-restart"),
	}}
	m, db, _ := m5Manager(t, prov)
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "delegate restart")
	if err != nil || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	child := m5ChildForInvocation(t, db, parent, batch.Invocations[0].ID)
	// Simulate a process that recorded the terminal child and its parent
	// invocation result, then died before scheduling the parent resume.
	m.bgMu.Lock()
	m.bgClosed = true
	m.bgMu.Unlock()
	resumed, err := m.Resume(ctx, child.ID, ResumeInput{Answer: "restart"})
	if err != nil || resumed.Status != domain.RunCompleted {
		t.Fatalf("child before restart = %+v, %v", resumed, err)
	}
	waitingParent, _ := db.GetRun(ctx, parent.ID)
	if waitingParent.Status != domain.RunWaiting || waitingParent.WaitReason != domain.WaitChild {
		t.Fatalf("parent was not left at durable retry point: %+v", waitingParent)
	}
	batch = m5ParentBatch(t, db, parent.ID)
	if batch.Invocations[0].Status != domain.InvSucceeded {
		t.Fatalf("parent result was not durably completed: %+v", batch.Invocations[0])
	}

	restarted := &Manager{Store: db, Provider: prov, Broker: m.Broker, Workspace: m.Workspace, OwnerID: "restarted", DisableSnapshots: true}
	if _, err := restarted.RecoverExpired(ctx); err != nil {
		t.Fatal(err)
	}
	finished := m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	if finished.FinalAnswer != "parent-after-restart" || m5EventCount(db, parent.ID, "run.resumed") != 1 {
		t.Fatalf("recovered parent = %+v", finished)
	}
	if got := m5EventCount(db, parent.ID, "child.done"); got != 1 {
		t.Fatalf("duplicate child_done events = %d", got)
	}
}

func TestM5ChildCompletionCommitFailureRecoversWithoutDuplicateResult(t *testing.T) {
	ctx := context.Background()
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("commit retry child")}),
		toolResp(domain.ToolCall{ProviderCallID: "q1", Name: domain.ToolAskUser, Arguments: json.RawMessage(`{"question":"retry?"}`)}),
		textOnly("child-commit-retry"),
		textOnly("parent-commit-retry"),
	}}
	m, db, _ := m5Manager(t, prov)
	store := &m5FailCompletionStore{Store: m.Store, fail: true}
	m.Store = store
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "delegate commit retry")
	if err != nil || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	child := m5ChildForInvocation(t, db, parent, batch.Invocations[0].ID)
	resumed, err := m.Resume(ctx, child.ID, ResumeInput{Answer: "retry"})
	if err == nil || resumed.Status != domain.RunCompleted {
		t.Fatalf("injected completion failure = %+v, %v", resumed, err)
	}
	waiting, _ := db.GetRun(ctx, parent.ID)
	if waiting.Status != domain.RunWaiting || waiting.WaitReason != domain.WaitChild {
		t.Fatalf("parent left retry point: %+v", waiting)
	}
	batch = m5ParentBatch(t, db, parent.ID)
	if batch.Invocations[0].Status != domain.InvRunning {
		t.Fatalf("failed commit changed parent invocation: %+v", batch.Invocations[0])
	}
	store.fail = false
	if _, err := m.RecoverExpired(ctx); err != nil {
		t.Fatal(err)
	}
	finished := m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	if finished.FinalAnswer != "parent-commit-retry" || m5EventCount(db, parent.ID, "child.done") != 1 || m5EventCount(db, parent.ID, "run.resumed") != 1 {
		t.Fatalf("recovered completion = %+v", finished)
	}
}

func TestM5ConcurrentDelegatesRespectLimitAndConserveBudget(t *testing.T) {
	ctx := context.Background()
	release := make(chan struct{})
	started := make(chan struct{}, 8)
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(
			domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("child one")},
			domain.ToolCall{ProviderCallID: "d2", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("child two")},
			domain.ToolCall{ProviderCallID: "d3", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("child three")},
		),
		textOnly("one"), textOnly("two"), textOnly("three"), textOnly("parent-concurrent"),
	}}
	prov.hook = func(call int, _ provider.Request) {
		if call >= 2 && call <= 4 {
			started <- struct{}{}
			<-release
		}
	}
	m, db, _ := m5Manager(t, prov)
	m.RuntimeLimits.MaxChildConcurrency = 2
	session, _ := m.CreateSession(ctx)
	type result struct {
		run storage.Run
		err error
	}
	done := make(chan result, 1)
	go func() {
		run, err := m.RunMessage(ctx, session.ID, "concurrent children")
		done <- result{run, err}
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("controlled children did not start")
		}
	}
	select {
	case <-started:
		t.Fatal("child concurrency limit was exceeded")
	case <-time.After(50 * time.Millisecond):
	}
	calls, maxActive := prov.stats()
	if calls != 3 || maxActive != 2 {
		t.Fatalf("before release calls=%d maxActive=%d", calls, maxActive)
	}
	close(release)
	var got result
	select {
	case got = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent parent did not finish")
	}
	if got.err != nil || got.run.Status != domain.RunCompleted || got.run.FinalAnswer != "parent-concurrent" {
		t.Fatalf("concurrent parent = %+v, %v", got.run, got.err)
	}
	if calls, maxActive = prov.stats(); calls != 5 || maxActive != 2 {
		t.Fatalf("after release calls=%d maxActive=%d", calls, maxActive)
	}
	if got.run.Budget.UsedChildRuns != 3 || got.run.Budget.UsedModelCalls != 5 || got.run.Budget.UsedToolCalls != 3 {
		t.Fatalf("parent budget not conserved: %+v", got.run.Budget)
	}
	children := m5Children(t, db, got.run)
	if len(children) != 3 {
		t.Fatalf("children = %+v", children)
	}
	var childModels int
	for _, child := range children {
		if child.Status != domain.RunCompleted || child.ParentInvocationID == "" {
			t.Fatalf("child = %+v", child)
		}
		childModels += child.Budget.UsedModelCalls
	}
	if childModels != 3 {
		t.Fatalf("child model total = %d", childModels)
	}
	if waits, resumes := m5EventCount(db, got.run.ID, "run.wait_child"), m5EventCount(db, got.run.ID, "run.resume"); waits != 1 || resumes != 1 {
		t.Fatalf("parent child wait/resume events were duplicated: waits=%d resumes=%d", waits, resumes)
	}
}

func TestM5ConcurrentChildWaitDoesNotBlockOtherChild(t *testing.T) {
	ctx := context.Background()
	prov := &m5RouteProvider{fn: func(call int, req provider.Request) (domain.ModelResponse, error) {
		if call == 1 {
			return toolResp(
				domain.ToolCall{ProviderCallID: "ask", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("ASK-CHILD")},
				domain.ToolCall{ProviderCallID: "done", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("DONE-CHILD")},
			), nil
		}
		text := messageText(req.Messages)
		if strings.Contains(text, "ASK-CHILD") {
			if strings.Contains(text, "User reply:") {
				return textOnly("ask-child-finished"), nil
			}
			return toolResp(domain.ToolCall{ProviderCallID: "q", Name: domain.ToolAskUser, Arguments: json.RawMessage(`{"question":"continue?"}`)}), nil
		}
		if strings.Contains(text, "DONE-CHILD") {
			return textOnly("done-child-finished"), nil
		}
		return textOnly("parent-after-both"), nil
	}}
	m, db, _ := m5Manager(t, prov)
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "concurrent wait")
	if err != nil || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	if len(batch.Invocations) != 2 {
		t.Fatalf("batch = %+v", batch)
	}
	var waiting, done storage.Run
	for _, inv := range batch.Invocations {
		child := m5ChildForInvocation(t, db, parent, inv.ID)
		if inv.ID == batch.Invocations[0].ID {
			waiting = child
		} else {
			done = child
		}
	}
	if waiting.Status != domain.RunWaiting || waiting.WaitReason != domain.WaitUser {
		t.Fatalf("waiting child = %+v", waiting)
	}
	if done.Status != domain.RunCompleted {
		t.Fatalf("independent child did not finish: %+v", done)
	}
	if batch.Invocations[0].Status != domain.InvRunning || batch.Invocations[1].Status != domain.InvSucceeded {
		t.Fatalf("parent invocation states = %+v", batch.Invocations)
	}
	if _, err := m.Resume(ctx, waiting.ID, ResumeInput{Answer: "yes"}); err != nil {
		t.Fatal(err)
	}
	finished := m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	if finished.FinalAnswer != "parent-after-both" {
		t.Fatalf("parent = %+v", finished)
	}
	batch = m5ParentBatch(t, db, parent.ID)
	for _, inv := range batch.Invocations {
		if inv.Status != domain.InvSucceeded || inv.Result == nil {
			t.Fatalf("unfinished parent invocation: %+v", inv)
		}
	}
	if m5EventCount(db, parent.ID, "run.wait_child") != 1 || m5EventCount(db, parent.ID, "run.resumed") != 1 {
		t.Fatal("concurrent suspension duplicated parent transitions")
	}
}

func TestM5MixedBatchFallsBackToSerialDrive(t *testing.T) {
	ctx := context.Background()
	childStarted := make(chan struct{})
	releaseChild := make(chan struct{})
	readStarted := make(chan struct{}, 1)
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(
			domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("serial-child")},
			domain.ToolCall{ProviderCallID: "r1", Name: "read_file", Arguments: json.RawMessage(`{"path":"note.txt"}`)}),
		textOnly("serial-child-done"),
		textOnly("serial-parent-done"),
	}}
	prov.hook = func(call int, _ provider.Request) {
		if call == 2 {
			close(childStarted)
			<-releaseChild
		}
	}
	m, db, _ := m5Manager(t, prov)
	m.Grants = []domain.Grant{{Tool: "read_file", Op: "call", ResourceScope: "", State: "active", Subject: "test"}}
	if err := m.Broker.Register(tools.Spec{
		Name: "read_file", Description: "observed read", Readonly: true, Idempotent: true, SideEffectClass: "none",
		Required: []string{"path"}, Parameters: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			readStarted <- struct{}{}
			return json.RawMessage(`{"content":"note"}`), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	session, _ := m.CreateSession(ctx)
	type mixedResult struct {
		run storage.Run
		err error
	}
	done := make(chan mixedResult, 1)
	go func() {
		run, err := m.RunMessage(ctx, session.ID, "mixed batch")
		done <- mixedResult{run, err}
	}()
	select {
	case <-childStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("child did not start")
	}
	select {
	case <-readStarted:
		t.Fatal("mixed batch executed non-delegate tool concurrently")
	case <-time.After(50 * time.Millisecond):
	}
	close(releaseChild)
	mixed := <-done
	if mixed.err != nil || mixed.run.Status != domain.RunCompleted {
		t.Fatalf("mixed serial parent = %+v, %v", mixed.run, mixed.err)
	}
	select {
	case <-readStarted:
	default:
		t.Fatalf("serial non-delegate tool did not run: %+v", m5ParentBatch(t, db, mixed.run.ID).Invocations)
	}
	runs, _ := db.ListRuns(ctx, session.ID)
	if len(runs) != 2 {
		t.Fatalf("mixed batch runs = %+v", runs)
	}
}

func TestM5ConcurrentWorkerPanicFailsParentInsteadOfStranding(t *testing.T) {
	ctx := context.Background()
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(
			domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("panic one")},
			domain.ToolCall{ProviderCallID: "d2", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("panic two")},
		),
	}}
	prov.hook = func(call int, _ provider.Request) {
		if call >= 2 {
			panic("worker panic fixture")
		}
	}
	m, db, _ := m5Manager(t, prov)
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "panic concurrency")
	if err != nil || parent.Status != domain.RunFailed {
		t.Fatalf("panicking concurrent parent = %+v, %v", parent, err)
	}
	current, err := db.GetRun(ctx, parent.ID)
	if err != nil || current.Status != domain.RunFailed || current.WaitReason != domain.WaitNone {
		t.Fatalf("parent was stranded after worker panic: %+v, %v", current, err)
	}
}

func TestM5InvalidDelegateMixedBatchFallsBackWithoutExtraChild(t *testing.T) {
	ctx := context.Background()
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(
			domain.ToolCall{ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("valid child")},
			domain.ToolCall{ProviderCallID: "d2", Name: domain.ToolDelegateTask, Arguments: json.RawMessage(`{}`)},
		),
		textOnly("valid-child-done"),
		textOnly("parent-handled-invalid"),
	}}
	m, db, _ := m5Manager(t, prov)
	session, _ := m.CreateSession(ctx)
	parent, err := m.RunMessage(ctx, session.ID, "invalid mixed delegates")
	if err != nil || parent.Status != domain.RunCompleted {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	if batch.Invocations[0].Status != domain.InvSucceeded || batch.Invocations[1].Status != domain.InvFailed {
		t.Fatalf("serial fallback results = %+v", batch.Invocations)
	}
	if got := len(m5Children(t, db, parent)); got != 1 {
		t.Fatalf("invalid delegate created %d children", got)
	}
}
