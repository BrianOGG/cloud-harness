package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

func TestSharedBrokerDispatchesBuiltInToolsToActiveManager(t *testing.T) {
	ctx := context.Background()
	parentMock := &mockprovider.Mock{Responses: []domain.ModelResponse{textOnly("parent")}}
	parentMgr, db, parentRoot := testManager(t, parentMock)
	parentMgr.DisableSnapshots = true
	parentMgr.SkipPlanner = true

	writeSkill := func(root, body string) {
		t.Helper()
		dir := filepath.Join(root, ".agents", "skills", "shared-demo")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		content := "---\nname: shared-demo\ndescription: demo skill\n---\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSkill(parentRoot, "FROM-PARENT-WORKSPACE")
	// Register built-in tools on parentMgr.Broker first.
	parentMgr.ensureTools()

	childRoot := t.TempDir()
	writeSkill(childRoot, "FROM-CHILD-WORKSPACE")

	childMock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{
			ProviderCallID: "s1",
			Name:           tools.LoadSkillName,
			Arguments:      json.RawMessage(`{"name":"shared-demo"}`),
		}),
		textOnly("child-done"),
	}}
	// Share parentMgr.Broker directly (matching child.go:309).
	childMgr := &Manager{
		Store:            db,
		Provider:         childMock,
		Broker:           parentMgr.Broker,
		Workspace:        childRoot,
		DisableSnapshots: true,
		DisableRepoMap:   true,
		SkipPlanner:      true,
		Depth:            0,
	}
	ses, err := childMgr.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := childMgr.RunMessage(ctx, ses.ID, "load shared-demo")
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("child run=%+v err=%v", run, err)
	}
	if len(childMock.Requests) != 2 {
		t.Fatalf("requests=%d, want 2", len(childMock.Requests))
	}
	body := messageText(childMock.Requests[1].Messages)
	if !strings.Contains(body, "FROM-CHILD-WORKSPACE") || strings.Contains(body, "FROM-PARENT-WORKSPACE") {
		t.Fatalf("shared broker dispatched load_skill to stale parent manager instead of active child manager:\n%s", body)
	}

	// Verify activeManager(ctx) resolves child depth for delegate_task on shared broker.
	deepChild := &Manager{Store: db, Broker: parentMgr.Broker, Workspace: childRoot, Depth: 1}
	deepCtx := withActiveManager(context.WithValue(ctx, runKey, run.ID), deepChild)
	res, err := parentMgr.Broker.Invoke(deepCtx, tools.Request{
		RunID:        run.ID,
		SessionID:    ses.ID,
		InvocationID: domain.NewID("inv_"),
		Tool:         domain.ToolDelegateTask,
		Args:         json.RawMessage(`{"goal":"nested child"}`),
		DefaultAllow: []string{domain.ToolDelegateTask},
		Now:          parentMgr.now(),
	})
	if err != nil || res.Error == nil || !strings.Contains(res.Error.Message, "a child run cannot delegate") {
		t.Fatalf("expected active child depth limit error on shared broker, got res=%+v err=%v", res, err)
	}
}

func TestAuthorizerDecisionsAndApprovalReasons(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{
			ProviderCallID: "w1",
			Name:           "write_file",
			Arguments:      json.RawMessage(`{"path":"draft.txt","content":"hello"}`),
		}),
	}}
	m, _, root := testManager(t, mock)
	m.DisableSnapshots = true
	m.SkipPlanner = true
	m.ensureTools()

	// 1. End-to-end WAITING(APPROVAL) surfaces structured approval reason in WaitInfo.
	ses, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(ctx, ses.ID, "write draft.txt")
	if err != nil || run.Status != domain.RunWaiting || run.WaitReason != domain.WaitApproval {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	waitInfo, err := m.WaitInfo(ctx, run)
	if err != nil || waitInfo.PendingInvocation == nil {
		t.Fatalf("waitInfo=%+v err=%v", waitInfo, err)
	}
	if !strings.Contains(waitInfo.PendingInvocation.Reason, "file modification requires approval") {
		t.Fatalf("expected explicit approval reason in WaitInfo, got %q", waitInfo.PendingInvocation.Reason)
	}

	// 2. Direct Authorizer unit checks for each decision layer.
	auth := m.authorizer()
	st := &loopState{approvalMode: "ask"}

	// Goal tool without goal -> AuthSourceGoalScope deny.
	dec, err := auth.Authorize(ctx, run, st, domain.Invocation{ID: "i1", Name: GoalToolGet})
	if err != nil || dec.Gate != domain.GateDeny || dec.Source != AuthSourceGoalScope {
		t.Fatalf("goal tool deny=%+v err=%v", dec, err)
	}
	// Goal tool with active goal -> AuthSourceGoalScope allow.
	stGoal := &loopState{goalID: "goal_1"}
	dec, err = auth.Authorize(ctx, run, stGoal, domain.Invocation{ID: "i2", Name: GoalToolGet})
	if err != nil || dec.Gate != domain.GateAllow || dec.Source != AuthSourceGoalScope {
		t.Fatalf("goal tool allow=%+v err=%v", dec, err)
	}
	// Child run calling root-only tool -> AuthSourceChildLimit deny.
	childRun := storage.Run{ID: "run_child", SessionID: ses.ID, ParentRunID: run.ID}
	dec, err = auth.Authorize(ctx, childRun, st, domain.Invocation{ID: "i3", Name: domain.ToolAskUser})
	if err != nil || dec.Gate != domain.GateDeny || dec.Source != AuthSourceChildLimit {
		t.Fatalf("child root-only deny=%+v err=%v", dec, err)
	}
	// Sensitive read + egress tool -> AuthSourceSensitiveGate deny.
	stSens := &loopState{sensitive: true, approvalMode: "ask"}
	dec, err = auth.Authorize(ctx, run, stSens, domain.Invocation{
		ID: "i4", Name: tools.ToolAskOracle, Arguments: json.RawMessage(`{"question":"review"}`),
	})
	if err != nil || dec.Gate != domain.GateDeny || dec.Source != AuthSourceSensitiveGate {
		t.Fatalf("sensitive egress deny=%+v err=%v", dec, err)
	}
	stSecret := &loopState{observedClassification: "secret", approvalMode: "ask"}
	dec, err = auth.Authorize(ctx, run, stSecret, domain.Invocation{
		ID: "i4_secret", Name: "run_command", Arguments: json.RawMessage(`{"command":"rm -rf tmpdir"}`),
	})
	if err != nil || dec.Gate != domain.GateDeny || dec.Source != AuthSourceSensitiveGate {
		t.Fatalf("secret egress must deny before command approval=%+v err=%v", dec, err)
	}
	// Dangerous command -> AuthSourceCommandGuard NeedsApproval with explicit reason.
	dec, err = auth.Authorize(ctx, run, st, domain.Invocation{
		ID: "i5", Name: "run_command", Arguments: json.RawMessage(`{"command":"rm -rf tmpdir"}`),
	})
	if err != nil || dec.Gate != domain.GateNeedsApproval || dec.Source != AuthSourceCommandGuard || !strings.Contains(dec.Reason, "dangerous command") {
		t.Fatalf("dangerous command=%+v err=%v", dec, err)
	}
	// Missing cwd -> AuthSourceInvalidArgs passthrough (GateAllow so execute returns CodeInvalidArgument).
	missingCwd, _ := json.Marshal(map[string]string{"command": "ls", "cwd": filepath.Join(root, "does-not-exist")})
	dec, err = auth.Authorize(ctx, run, st, domain.Invocation{
		ID: "i6", Name: "run_command", Arguments: missingCwd,
	})
	if err != nil || dec.Gate != domain.GateAllow || dec.Source != AuthSourceInvalidArgs {
		t.Fatalf("missing cwd passthrough=%+v err=%v", dec, err)
	}
}

func TestAskReadonlyMCPWaitsForDecision(t *testing.T) {
	for _, decision := range []string{"approve", "deny"} {
		t.Run(decision, func(t *testing.T) {
			ctx := t.Context()
			const name = "mcp.local.qa_double"
			mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
				toolResp(domain.ToolCall{ProviderCallID: "double", Name: name, Arguments: json.RawMessage(`{"n":37}`)}),
				textOnly("done"),
			}}
			m, _, _ := testManager(t, mock)
			m.DisableSnapshots = true
			calls := 0
			if err := m.Broker.Register(tools.Spec{Name: name, Readonly: true, SideEffectClass: "none", Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
				calls++
				return json.RawMessage(`{"value":74}`), nil
			}}); err != nil {
				t.Fatal(err)
			}
			session, err := m.CreateSession(ctx)
			if err != nil {
				t.Fatal(err)
			}
			run, err := m.RunMessage(ctx, session.ID, "double 37")
			if err != nil || run.WaitReason != domain.WaitApproval || calls != 0 {
				t.Fatalf("before decision: %s, calls %d, %v", run.WaitReason, calls, err)
			}
			run, err = m.Resume(ctx, run.ID, ResumeInput{Decision: decision})
			want := 0
			if decision == "approve" {
				want = 1
			}
			if err != nil || run.Status != domain.RunCompleted || calls != want {
				t.Fatalf("after decision: %s, calls %d, %v", run.Status, calls, err)
			}
		})
	}
}

func TestReadonlyMCPApprovalThenChildApproval(t *testing.T) {
	ctx := t.Context()
	const name = "mcp.local.double"
	prov := &m5Provider{responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "double", Name: name, Arguments: json.RawMessage(`{"n":37}`)},
			domain.ToolCall{ProviderCallID: "delegate", Name: domain.ToolDelegateTask, Arguments: m5DelegateArgs("write the result")}),
		toolResp(domain.ToolCall{ProviderCallID: "write", Name: "write_file", Arguments: json.RawMessage(`{"path":"result.txt","content":"74"}`)}),
		textOnly("child done"), textOnly("parent done"),
	}}
	m, db, _ := m5Manager(t, prov)
	calls := 0
	if err := m.Broker.Register(tools.Spec{Name: name, Readonly: true, SideEffectClass: "none", Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
		calls++
		return json.RawMessage(`{"value":74}`), nil
	}}); err != nil {
		t.Fatal(err)
	}
	parent, err := m.RunMessage(ctx, routingSession(t, m), "double then delegate")
	if err != nil || parent.WaitReason != domain.WaitApproval {
		t.Fatalf("parent wait %s, %v", parent.WaitReason, err)
	}
	parent, err = m.Resume(ctx, parent.ID, ResumeInput{Decision: "approve"})
	if err != nil || parent.WaitReason != domain.WaitChild {
		t.Fatalf("child wait %s, %v", parent.WaitReason, err)
	}
	batch := m5ParentBatch(t, db, parent.ID)
	if len(batch.Invocations) != 2 || batch.Invocations[0].Status != domain.InvSucceeded {
		t.Fatalf("batch %+v", batch)
	}
	child := m5ChildForInvocation(t, db, parent, batch.Invocations[1].ID)
	if _, err = m.Resume(ctx, child.ID, ResumeInput{Decision: "approve"}); err != nil {
		t.Fatal(err)
	}
	m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	if calls != 1 {
		t.Fatalf("MCP calls = %d", calls)
	}
}
