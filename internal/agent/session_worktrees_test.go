package agent

import (
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func testIsolatedSession(t *testing.T, m *Manager) storage.Session {
	t.Helper()
	s, err := m.CreateIsolatedSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSessionWorktreeSecondTurnAndSnapshotRetention(t *testing.T) {
	ctx := t.Context()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(snapshotWrite("first-write", "note.txt", "from first turn\n")), textOnly("done"),
		toolResp(domain.ToolCall{ProviderCallID: "read", Name: "read_file", Arguments: json.RawMessage(`{"path":"note.txt"}`)}), textOnly("read"),
	}}
	m, db, root := isolationManager(t, mock)
	s := testIsolatedSession(t, m)
	first, err := m.RunMessage(ctx, s.ID, "write")
	if err != nil || first.Status != domain.RunWaiting {
		t.Fatalf("first turn: %+v %v", first, err)
	}
	wait, err := m.WaitInfo(ctx, first)
	if err != nil || wait.PendingInvocation == nil || !strings.Contains(wait.PendingInvocation.ResourceScope, s.Worktree.Path) {
		t.Fatalf("wrong approval scope: %+v %v", wait, err)
	}
	if _, err = m.RunMessage(ctx, s.ID, "interleave"); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("overlap with approval wait: %v", err)
	}
	// Resume and send the second turn from a fresh manager without --worktree.
	restarted := &Manager{Store: db, Provider: mock, Workspace: root, Broker: m.Broker, SkipPlanner: true}
	first, err = restarted.Resume(ctx, first.ID, ResumeInput{Decision: "approve"})
	if err != nil || first.Status != domain.RunCompleted {
		t.Fatalf("resume: %+v %v", first, err)
	}
	second, err := restarted.RunMessage(ctx, s.ID, "read")
	if err != nil || second.Status != domain.RunCompleted {
		t.Fatalf("second turn: %+v %v", second, err)
	}
	if first.ID == second.ID || first.WorkspaceID != second.WorkspaceID || first.WorktreeBaseSHA != s.Worktree.BaseSHA || second.WorktreeBaseSHA != first.WorktreeBaseSHA || first.WorktreePath != s.Worktree.Path || second.WorktreePath != s.Worktree.Path || second.WorktreeOwner() != s.ID {
		t.Fatalf("binding changed: %+v %+v", first, second)
	}
	batches, err := db.LoadBatches(ctx, second.ID)
	if err != nil || len(batches) != 1 || !strings.Contains(string(batches[0].Invocations[0].Result.Data), "from first turn") {
		t.Fatalf("second turn read: %+v %v", batches, err)
	}
	if isolationRead(t, root, "note.txt") != "before\n" {
		t.Fatal("main file changed")
	}
	_, records := workspaceRecords(t, db, s.Worktree.Path)
	runs := map[string]bool{}
	for _, rec := range records {
		if rec.WorkspaceID != first.WorkspaceID || rec.WorkspacePath != s.Worktree.Path {
			t.Fatalf("snapshot routing: %+v", rec)
		}
		runs[rec.RunID] = true
	}
	if !runs[first.ID] {
		t.Fatalf("first turn snapshots missing: %+v", records)
	}
	if _, err := os.Stat(filepath.Join(root, ".cloud-harness", "snapshots")); !os.IsNotExist(err) {
		t.Fatalf("main shadow touched: %v", err)
	}
	// A legacy --worktree session still allocates a distinct checkout per run.
	legacy := runSnapshotMessage(t, m)
	if legacy.WorktreeOwner() != legacy.ID || legacy.WorktreePath == s.Worktree.Path || legacy.WorkspaceID == first.WorkspaceID {
		t.Fatalf("legacy checkout: %+v", legacy)
	}
	if err := db.SetSessionWorktreeState(ctx, s.ID, "retained"); err != nil {
		t.Fatal(err)
	}
	pruned, err := db.PruneRuns(ctx, time.Now().Add(time.Hour))
	if err != nil || pruned.RunsToDelete < 3 {
		t.Fatalf("prune: %+v %v", pruned, err)
	}
	saved, err := db.GetSession(ctx, s.ID)
	if err != nil || saved.Worktree == nil || saved.Worktree.State != "retained" || saved.Worktree.BaseSHA != s.Worktree.BaseSHA || isolationRead(t, saved.Worktree.Path, "note.txt") != "from first turn\n" {
		t.Fatalf("prune lost checkout: %+v %v", saved, err)
	}
}

func TestSessionWorktreeChildApprovalWakesParent(t *testing.T) {
	ctx := t.Context()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "delegate", Name: domain.ToolDelegateTask, Arguments: json.RawMessage(`{"goal":"write note.txt"}`)}),
		toolResp(snapshotWrite("write", "note.txt", "approved\n")),
		textOnly("child done"),
		textOnly("parent done"),
	}}
	m, db, root := isolationManager(t, mock)
	session := testIsolatedSession(t, m)
	parent, err := m.RunMessage(ctx, session.ID, "delegate a write")
	if err != nil || parent.Status != domain.RunWaiting || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent: %+v %v", parent, err)
	}
	runs, err := db.ListRuns(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	var child storage.Run
	for _, candidate := range runs {
		if candidate.ParentRunID == parent.ID {
			child = candidate
		}
	}
	if child.Status != domain.RunWaiting || child.WaitReason != domain.WaitApproval || !sameWorkspacePath(child.WorkspacePath, session.Worktree.Path) {
		t.Fatalf("child: %+v", child)
	}

	// Simulate a fresh process without the session-worktree executor already
	// selected. Resume must delegate to it, release the child checkout lock,
	// then wake the parent instead of deadlocking on the parent's exclusive lock.
	restarted := &Manager{Store: db, Provider: mock, Workspace: root, Broker: m.Broker, SkipPlanner: true}
	resumed, err := restarted.Resume(ctx, child.ID, ResumeInput{Decision: "approve"})
	if err != nil || resumed.Status != domain.RunCompleted {
		t.Fatalf("child resume: %+v %v", resumed, err)
	}
	finished := m5WaitRun(t, db, parent.ID, domain.RunCompleted, domain.WaitNone)
	if finished.FinalAnswer != "parent done" {
		t.Fatalf("parent answer=%q", finished.FinalAnswer)
	}
	if got := isolationRead(t, root, "note.txt"); got != "before\n" {
		t.Fatalf("child write escaped to main checkout: %q", got)
	}
	if got := isolationRead(t, session.Worktree.Path, "note.txt"); got != "approved\n" {
		t.Fatalf("session worktree note.txt=%q", got)
	}
}

func TestSessionTurnsWithSeparateGitDir(t *testing.T) {
	m, _, root := isolationManager(t, &mockprovider.Mock{Responses: []domain.ModelResponse{textOnly("first"), textOnly("second")}})
	isolationGit(t, root, "init", "-q", "--separate-git-dir", filepath.Join(t.TempDir(), "git metadata"))
	s := testIsolatedSession(t, m)
	for _, prompt := range []string{"first", "second"} {
		run, err := m.RunMessage(t.Context(), s.ID, prompt)
		if err != nil || run.Status != domain.RunCompleted || run.WorktreePath != s.Worktree.Path || run.WorktreeBaseSHA != s.Worktree.BaseSHA {
			t.Fatalf("%s turn on separate git dir: %+v %v", prompt, run, err)
		}
	}
}

func TestSessionWorktreeConcurrentDistinctSessions(t *testing.T) {
	p := newBlockingProvider(nil)
	m, _, _ := isolationManager(t, p)
	a, b := testIsolatedSession(t, m), testIsolatedSession(t, m)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	x, err := m.StartMessage(ctx, a.ID, "a", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.Cancel(ctx, x.Run.ID); waitDone(t, x) }()
	y, err := m.StartMessage(ctx, b.ID, "b", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.Cancel(ctx, y.Run.ID); waitDone(t, y) }()
	for range 2 {
		select {
		case <-p.blocked:
		case <-ctx.Done():
			t.Fatal("distinct checkouts failed to execute concurrently")
		}
	}
	if x.Run.WorktreePath == y.Run.WorktreePath || x.Run.WorkspaceID == y.Run.WorkspaceID {
		t.Fatal("sessions shared checkout")
	}
	if _, err := m.StartMessage(ctx, a.ID, "same checkout", RunOptions{}); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("overlap allowed: %v", err)
	}
}

func TestSessionWorktreeTerminalCommandEvidence(t *testing.T) {
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "test", Name: "run_command", Arguments: json.RawMessage(`{"command":"go test ./..."}`)}), textOnly("done"),
	}}
	m, db, root := isolationManager(t, mock)
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/test\n\ngo 1.22\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sample.go"), []byte("package sample\n"), 0644); err != nil {
		t.Fatal(err)
	}
	isolationGit(t, root, "add", "go.mod", "sample.go")
	isolationGit(t, root, "commit", "-qm", "test module")
	s := testIsolatedSession(t, m)
	run, err := m.RunMessage(t.Context(), s.ID, "test")
	if err == nil && run.Status == domain.RunWaiting {
		run, err = m.Resume(t.Context(), run.ID, ResumeInput{Decision: "approve"})
	}
	saved, readErr := db.GetSession(t.Context(), s.ID)
	if err != nil || readErr != nil || run.Status != domain.RunCompleted || saved.Worktree.TestResult != "上次测试通过" {
		batches, _ := db.LoadBatches(t.Context(), run.ID)
		t.Fatalf("terminal command evidence %q: %+v, %+v %v %v", saved.Worktree.TestResult, run, batches, err, readErr)
	}
}

func TestSessionTurnUsesWorkspacePolicy(t *testing.T) {
	// Untracked project policy must continue restricting tools inside the session.
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{toolResp(snapshotWrite("denied", "note.txt", "denied\n")), textOnly("done")}}
	m, _, root := isolationManager(t, mock)
	path := filepath.Join(root, ".cloud-harness", "policy.json")
	if err := os.WriteFile(path, []byte(`{"rules":[{"effect":"deny","tool":"write_file","path_glob":"note.txt"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	s := testIsolatedSession(t, m)
	run, err := m.RunMessageWithOptions(t.Context(), s.ID, "write", RunOptions{ApprovalMode: "full-auto"})
	if err != nil {
		t.Fatal(err)
	}
	batches, err := m.Store.LoadBatches(t.Context(), run.ID)
	if err != nil || len(batches) != 1 || batches[0].Invocations[0].Dispatched || isolationRead(t, s.Worktree.Path, "note.txt") != "before\n" {
		t.Fatalf("worktree lost project deny: %+v %v", batches, err)
	}
}
