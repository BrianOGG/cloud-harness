package agent

import (
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

func workspaceSessionManager(t *testing.T, mock *mockprovider.Mock) (*Manager, *sqlite.DB, string) {
	t.Helper()
	root := t.TempDir()
	db, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	broker := tools.NewBroker(db, db)
	if err := tools.RegisterLocal(broker, root); err != nil {
		t.Fatal(err)
	}
	return &Manager{Store: db, Provider: mock, Broker: broker, Workspace: root, OwnerID: "workspace-test", SkipPlanner: true, DisableSnapshots: true}, db, root
}

func writeCall(path, content string) domain.ToolCall {
	return domain.ToolCall{ProviderCallID: "write-" + path, Name: "write_file", Arguments: json.RawMessage(`{"path":` + strconvQuote(path) + `,"content":` + strconvQuote(content) + `}`)}
}

func strconvQuote(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func TestSessionWorkspacePlanApprovalUsesBoundProject(t *testing.T) {
	ctx := t.Context()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{textOnly("create note.txt"), textOnly("done")}}
	m, _, root := workspaceSessionManager(t, mock)
	chosen := t.TempDir()
	session, err := m.CreateSessionInWorkspace(ctx, chosen)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := m.RunMessageWithOptions(ctx, session.ID, "plan", RunOptions{Plan: true})
	if err != nil || plan.ProjectID == "" || plan.Status != domain.RunCompleted {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	changed := session
	changed.WorkspacePath = root
	if _, err := m.approvedPlan(ctx, changed, plan.ID); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("expected project mismatch, got %v", err)
	}
	run, err := m.RunMessageWithOptions(ctx, session.ID, "", RunOptions{PlanSourceRunID: plan.ID})
	if err != nil || run.Status != domain.RunCompleted || run.ProjectID != plan.ProjectID || run.WorkspacePath != chosen {
		t.Fatalf("implementation: %+v %v", run, err)
	}
}

func TestSessionWorkspaceRelativeWriteAndCommandStayInChosenDirectory(t *testing.T) {
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(writeCall("note.txt", "chosen"), domain.ToolCall{ProviderCallID: "pwd", Name: "run_command", Arguments: json.RawMessage(`{"command":"pwd"}`)}),
		textOnly("done"),
	}}
	m, db, root := workspaceSessionManager(t, mock)
	chosen := t.TempDir()
	ses, err := m.CreateSessionInWorkspace(t.Context(), chosen)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessageWithOptions(t.Context(), ses.ID, "write", RunOptions{ApprovalMode: "workspace-write"})
	if err != nil || run.Status != domain.RunCompleted || run.WorkspacePath != chosen {
		t.Fatalf("run %+v err %v", run, err)
	}
	if data, err := os.ReadFile(filepath.Join(chosen, "note.txt")); err != nil || string(data) != "chosen" {
		t.Fatalf("chosen file %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(root, "note.txt")); !os.IsNotExist(err) {
		t.Fatalf("default workspace polluted: %v", err)
	}
	batches, err := db.LoadBatches(t.Context(), run.ID)
	if err != nil || len(batches) != 1 || !strings.Contains(string(batches[0].Invocations[1].Result.Data), chosen) {
		t.Fatalf("command did not run in chosen root: %+v %v", batches, err)
	}
}

func TestSessionWorkspaceWriteScopeAndTwoDirectories(t *testing.T) {
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(writeCall("one.txt", "one"), writeCall("../outside.txt", "escape")), textOnly("one"),
		toolResp(writeCall("two.txt", "two")), textOnly("two"),
	}}
	m, db, root := workspaceSessionManager(t, mock)
	a, b := t.TempDir(), t.TempDir()
	sa, err := m.CreateSessionInWorkspace(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	sb, err := m.CreateSessionInWorkspace(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	ra, err := m.RunMessageWithOptions(t.Context(), sa.ID, "write", RunOptions{ApprovalMode: "workspace-write"})
	if err != nil || ra.Status != domain.RunCompleted {
		t.Fatalf("first %+v %v", ra, err)
	}
	rb, err := m.RunMessageWithOptions(t.Context(), sb.ID, "write", RunOptions{ApprovalMode: "workspace-write"})
	if err != nil || rb.Status != domain.RunCompleted {
		t.Fatalf("second %+v %v", rb, err)
	}
	for path, want := range map[string]string{filepath.Join(a, "one.txt"): "one", filepath.Join(b, "two.txt"): "two"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("%s=%q %v", path, data, err)
		}
	}
	for _, path := range []string{filepath.Join(root, "outside.txt"), filepath.Join(b, "one.txt"), filepath.Join(a, "two.txt")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("workspace isolation violation at %s", path)
		}
	}
	batches, err := db.LoadBatches(t.Context(), ra.ID)
	if err != nil || len(batches) != 1 || batches[0].Invocations[1].Status != domain.InvDenied {
		t.Fatalf("outside write was not denied: %+v %v", batches, err)
	}
}

func TestSessionWorkspaceApprovalSurvivesManagerRestart(t *testing.T) {
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{toolResp(writeCall("approved.txt", "after")), textOnly("done")}}
	m, _, root := workspaceSessionManager(t, mock)
	chosen := t.TempDir()
	ses, err := m.CreateSessionInWorkspace(t.Context(), chosen)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessageWithOptions(t.Context(), ses.ID, "write", RunOptions{ApprovalMode: "safe"})
	if err != nil || run.Status != domain.RunWaiting {
		t.Fatalf("initial %+v %v", run, err)
	}
	broker := tools.NewBroker(m.Store, m.Store)
	if err := tools.RegisterLocal(broker, root); err != nil {
		t.Fatal(err)
	}
	restarted := &Manager{Store: m.Store, Provider: mock, Broker: broker, Workspace: root, OwnerID: "restart", SkipPlanner: true, DisableSnapshots: true}
	run, err = restarted.Resume(t.Context(), run.ID, ResumeInput{Decision: "approve"})
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("resume %+v %v", run, err)
	}
	if data, err := os.ReadFile(filepath.Join(chosen, "approved.txt")); err != nil || string(data) != "after" {
		t.Fatalf("approved write %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(root, "approved.txt")); !os.IsNotExist(err) {
		t.Fatal("restart wrote to default workspace")
	}
}

func TestSessionWorkspaceMissingDirectoryConflicts(t *testing.T) {
	m, _, _ := workspaceSessionManager(t, &mockprovider.Mock{})
	base := t.TempDir()
	chosen := filepath.Join(base, "chosen")
	if err := os.Mkdir(chosen, 0o755); err != nil {
		t.Fatal(err)
	}
	ses, err := m.CreateSessionInWorkspace(t.Context(), chosen)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(chosen); err != nil {
		t.Fatal(err)
	}
	_, err = m.RunMessage(t.Context(), ses.ID, "hello")
	if !domain.IsCode(err, domain.CodeConflict) || !strings.Contains(err.Error(), "工作区目录不存在："+chosen) {
		t.Fatalf("missing workspace error %v", err)
	}
}

func TestSessionWorkspaceAtReferenceAndUntrustedPolicy(t *testing.T) {
	isolatedPolicyConfig(t)
	mock := &mockprovider.Mock{}
	m, _, _ := workspaceSessionManager(t, mock)
	chosen := t.TempDir()
	if err := os.WriteFile(filepath.Join(chosen, "note.txt"), []byte("chosen reference"), 0o644); err != nil {
		t.Fatal(err)
	}
	ses, err := m.CreateSessionInWorkspace(t.Context(), chosen)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessageWithOptions(t.Context(), ses.ID, "read @file:note.txt", RunOptions{ApprovalMode: "workspace-write"})
	if err != nil || run.Status != domain.RunCompleted || !strings.Contains(mock.Requests[0].Messages[len(mock.Requests[0].Messages)-1].Content, "chosen reference") {
		t.Fatalf("@ reference run %+v requests %+v err %v", run, mock.Requests, err)
	}

	// An untrusted workspace policy cannot broaden authority. After trusting the
	// exact content, the same write is allowed without an approval pause.
	policy := `{"rules":[{"tool":"write_file","path_glob":"trusted.txt","effect":"allow"}]}`
	putUntrusted(t, filepath.Join(chosen, security.ControlDir, security.TrustPolicyFile), policy)
	mock.Responses = []domain.ModelResponse{toolResp(writeCall("trusted.txt", "trusted")), textOnly("done")}
	run, err = m.RunMessageWithOptions(t.Context(), ses.ID, "write", RunOptions{ApprovalMode: "ask"})
	if err != nil || run.Status != domain.RunWaiting {
		t.Fatalf("untrusted policy broadened authority: %+v %v", run, err)
	}
	if _, err := m.Cancel(t.Context(), run.ID); err != nil {
		t.Fatal(err)
	}
	dir, err := security.ConfigDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if err := security.TrustContent(chosen, dir, map[string][]byte{security.TrustPolicyFile: []byte(policy)}, m.now()); err != nil {
		t.Fatal(err)
	}
	mock.Responses = []domain.ModelResponse{toolResp(writeCall("trusted.txt", "trusted")), textOnly("done")}
	run, err = m.RunMessageWithOptions(t.Context(), ses.ID, "write", RunOptions{ApprovalMode: "ask"})
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("trusted policy did not apply in chosen root: %+v %v", run, err)
	}
}
