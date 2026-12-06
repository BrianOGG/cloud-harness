package agent

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/BrianOGG/cloud-harness/internal/testenv"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/hooks"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

type followUpProvider struct {
	mock             mockprovider.Mock
	once             sync.Once
	entered, release chan struct{}
}

func (*followUpProvider) Name() string { return "mock" }
func (p *followUpProvider) Complete(ctx context.Context, req provider.Request) (domain.ModelResponse, error) {
	p.once.Do(func() {
		close(p.entered)
		select {
		case <-p.release:
		case <-ctx.Done():
		}
	})
	return p.mock.Complete(ctx, req)
}

func TestFollowUpSteeringSupersedesUndispatchedCallAndRespectsBudget(t *testing.T) {
	ctx := t.Context()
	p := &followUpProvider{entered: make(chan struct{}), release: make(chan struct{}), mock: mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "old", Name: "write_file", Arguments: json.RawMessage(`{"path":"stale","content":"stale"}`)}),
	}}}
	m, session := backgroundManager(t, p)
	m.SkipPlanner = true
	m.UseBudget = true
	m.InitialBudget = domain.DefaultBudget()
	m.InitialBudget.MaxModelCalls = 1
	ex, err := m.StartMessage(ctx, session.ID, "initial", RunOptions{ApprovalMode: "full-auto", ReasoningEffort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	<-p.entered
	steer := storage.FollowUp{SessionID: session.ID, RunID: ex.Run.ID, ID: "s1", Mode: "steer", Content: "use a table"}
	if _, err = m.SubmitFollowUp(ctx, steer); err != nil {
		t.Fatal(err)
	}
	next := storage.FollowUp{SessionID: session.ID, RunID: ex.Run.ID, ID: "q1", Mode: "next", Content: "next task"}
	if _, err = m.SubmitFollowUp(ctx, next); err != nil {
		t.Fatal(err)
	}
	if got, err := m.dispatchNext(ctx, nil); err != nil || got != nil {
		t.Fatalf("dispatched during model call: %v %v", got, err)
	}
	close(p.release)
	paused, err := ex.Wait(ctx)
	if err != nil || paused.WaitReason != domain.WaitBudget {
		t.Fatalf("wait: %+v %v", paused, err)
	}
	if _, err := os.Stat(filepath.Join(m.Workspace, "stale")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("superseded call executed: %v", err)
	}
	if batches, err := m.Store.LoadBatches(ctx, paused.ID); err != nil || len(batches) > 0 {
		t.Fatalf("unexpected batch: %+v %v", batches, err)
	}
	snap, err := m.loadCheckpoint(ctx, paused.ID)
	if err != nil || snap.Messages[len(snap.Messages)-1].Content != steer.Content || snap.ApprovalMode != "full-auto" {
		t.Fatalf("steered checkpoint: %v %v", snap, err)
	}
	if got, err := m.dispatchNext(ctx, nil); err != nil || got != nil {
		t.Fatalf("dispatched during budget wait: %v %v", got, err)
	}
	if retry, err := m.SubmitFollowUp(ctx, steer); err != nil || retry.Status != "applied" {
		t.Fatalf("uncertain acknowledgment: %+v %v", retry, err)
	}
	// Resuming the source is an independent, explicit budget decision.
	done, err := m.Resume(ctx, paused.ID, ResumeInput{ExtraModelCalls: 1})
	if err != nil || done.Status != domain.RunCompleted || done.FinalAnswer != "Mock answer: use a table" {
		t.Fatalf("resumed: %+v %v", done, err)
	}
	seen := 0
	for _, msg := range p.mock.Requests[1].Messages {
		if msg.Content == steer.Content {
			seen++
		}
	}
	if seen != 1 || len(p.mock.Requests[1].Continuation) != 0 {
		t.Fatalf("replayed steering or stale continuation: %+v", p.mock.Requests[1])
	}
	if err := m.Store.SaveSessionPreferences(ctx, storage.SessionPreferences{SessionID: session.ID, ApprovalMode: "safe", ModelID: "default", ReasoningEffort: "low"}); err != nil {
		t.Fatal(err)
	}
	queued, err := m.dispatchNext(ctx, nil)
	if err != nil || queued == nil {
		t.Fatalf("dispatch: %v %v", queued, err)
	}
	child, err := queued.Wait(ctx)
	if err != nil || child.Status != domain.RunCompleted || child.ID == done.ID || child.ParentRunID != "" || child.SessionID != session.ID {
		t.Fatalf("next: %+v %v", child, err)
	}
	queuedSnap, err := m.loadCheckpoint(ctx, child.ID)
	if err != nil || queuedSnap.ApprovalMode != "safe" || queuedSnap.ReasoningEffort != "high" {
		t.Fatalf("next options: %+v %v", queuedSnap, err)
	}
	history, err := m.Store.GetHistory(ctx, done.TurnID)
	if err != nil || !strings.Contains(history.RawText, steer.Content) {
		t.Fatalf("next turn lost steering: %+v %v", history, err)
	}
	items, err := m.Store.ListFollowUps(ctx, session.ID)
	if err != nil || len(items) != 2 || items[1].DispatchedRunID != child.ID {
		t.Fatalf("queue: %+v %v", items, err)
	}
	page, err := m.Store.ListMessages(ctx, session.ID, nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	seen = 0
	for _, msg := range page.Messages {
		if msg.Kind == "steer" && msg.Role == "user" && msg.RunID == done.ID && msg.TurnID == done.TurnID && msg.Content == steer.Content {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("transcript steering count: %d", seen)
	}
}

// Interleave two ordinary user changes immediately after preflight, before
// the real SQLite commit. This fixes the ordering without a timing assumption.
type changeBeforeSteeringCommit struct{ storage.Store }

func (s changeBeforeSteeringCommit) ConsumeSteering(ctx context.Context, run storage.Run, owner string, lease int64, now time.Time, checked storage.FollowUp, rejection *domain.Error, checkpoint func() ([]byte, error)) (bool, error) {
	if checked.Revision == 1 && (checked.ID == "edit" || checked.ID == "revoke") {
		change := checked
		change.Content = "deniededit"
		if _, err := s.ChangeFollowUp(ctx, change, checked.ID == "revoke"); err != nil {
			return false, err
		}
	}
	return s.Store.ConsumeSteering(ctx, run, owner, lease, now, checked, rejection, checkpoint)
}

func TestFollowUpSteeringUsesPinnedPromptHookOnExactRevision(t *testing.T) {
	testenv.RequireProgramIsolation(t)
	ctx := t.Context()
	p := &followUpProvider{entered: make(chan struct{}), release: make(chan struct{})}
	m, session := backgroundManager(t, p)
	m.Store = changeBeforeSteeringCommit{m.Store}
	m.SkipPlanner = true
	putAgentHooks(t, m.Workspace, map[hooks.Point][]hooks.Action{hooks.UserPromptSubmit: {{Type: "starlark", Script: `def main():
    prompt = broker.invoke("hook.input", {})["data"]["prompt"]
    if prompt.startswith("denied"):
        return {"exit_code": 2, "stderr": "steering rejected"}
    if prompt == "acceptedsteer":
        return {"exit_code": 1, "stderr": "steering warning"}
    return {"exit_code": 0}
`}}}, false)
	ex, err := m.StartMessage(ctx, session.ID, "initial", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	<-p.entered
	// A later change to workspace hooks cannot weaken this run's snapshot.
	putAgentHooks(t, m.Workspace, nil, false)
	for _, f := range []storage.FollowUp{
		{ID: "direct", Content: "denieddirect"},
		{ID: "edit", Content: "allowedold"},
		{ID: "revoke", Content: "revokedtext"},
		{ID: "accept", Content: "acceptedsteer"},
	} {
		f.RunID, f.SessionID, f.Mode = ex.Run.ID, session.ID, "steer"
		if _, err := m.SubmitFollowUp(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	close(p.release)
	done, err := ex.Wait(ctx)
	if err != nil || done.Status != domain.RunCompleted || len(p.mock.Requests) != 2 {
		t.Fatalf("steered run: %+v requests=%d err=%v", done, len(p.mock.Requests), err)
	}
	rows, err := m.Store.ListFollowUps(ctx, session.ID)
	if err != nil || len(rows) != 4 || rows[0].Status != "failed" || rows[1].Status != "failed" || rows[1].Revision != 3 ||
		rows[2].Status != "cancelled" || rows[3].Status != "applied" {
		t.Fatalf("steering decisions: %+v %v", rows, err)
	}
	for _, row := range rows[:2] {
		if !strings.Contains(row.Detail, "steering rejected") {
			t.Fatalf("missing hook rejection: %+v", row)
		}
	}
	blocked, warned := 0, 0
	for _, event := range hookEvents(t, m.Store, done.ID) {
		if event.Point == hooks.UserPromptSubmit && event.Blocked {
			blocked++
		}
		if event.Point == hooks.UserPromptSubmit && event.Warning {
			warned++
		}
	}
	if blocked != 2 || warned != 1 {
		t.Fatalf("prompt hook audit: blocked=%d warned=%d", blocked, warned)
	}
	page, err := m.Store.ListMessages(ctx, session.ID, nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	var steers []string
	for _, msg := range page.Messages {
		if msg.Kind == "steer" {
			steers = append(steers, msg.Content)
		}
	}
	if len(steers) != 1 || steers[0] != "acceptedsteer" {
		t.Fatalf("transcript: %v", steers)
	}
	snap, err := m.loadCheckpoint(ctx, done.ID)
	if err != nil {
		t.Fatal(err)
	}
	history, err := m.Store.GetHistory(ctx, done.TurnID)
	if err != nil {
		t.Fatal(err)
	}
	for _, projection := range []string{string(must(t, p.mock.Requests)), string(must(t, snap.Messages)), history.RawText} {
		if !strings.Contains(projection, "acceptedsteer") {
			t.Fatalf("accepted steering missing: %s", projection)
		}
		for _, excluded := range []string{"denieddirect", "allowedold", "deniededit", "revokedtext"} {
			if strings.Contains(projection, excluded) {
				t.Fatalf("unchecked or rejected content reached model history: %s", excluded)
			}
		}
	}
}

func TestFollowUpQueuedPlanCannotWidenWithLaterPreferences(t *testing.T) {
	ctx := t.Context()
	p := &followUpProvider{entered: make(chan struct{}), release: make(chan struct{})}
	m, session := backgroundManager(t, p)
	m.SkipPlanner = true
	ex, err := m.StartMessage(ctx, session.ID, "plan", RunOptions{Plan: true, ApprovalMode: "safe"})
	if err != nil {
		t.Fatal(err)
	}
	<-p.entered
	f := storage.FollowUp{SessionID: session.ID, RunID: ex.Run.ID, ID: "q", Mode: "next", Content: "continue"}
	if _, err := m.SubmitFollowUp(ctx, f); err != nil {
		t.Fatal(err)
	}
	close(p.release)
	waitDone(t, ex)
	if err := m.Store.SaveSessionPreferences(ctx, storage.SessionPreferences{SessionID: session.ID, ApprovalMode: "full-auto", ModelID: "default"}); err != nil {
		t.Fatal(err)
	}
	q, err := m.dispatchNext(ctx, nil)
	if err != nil || q == nil {
		t.Fatalf("dispatch: %v %v", q, err)
	}
	waitDone(t, q)
	snap, err := m.loadCheckpoint(ctx, q.Run.ID)
	if err != nil || !snap.PlanMode || snap.ApprovalMode != "safe" {
		t.Fatalf("plan/permissions widened: %+v %v", snap, err)
	}
}

func TestFollowUpApprovalModeCannotPromoteAsk(t *testing.T) {
	for _, modes := range [][2]string{{"ask", "safe"}, {"safe", "ask"}, {"", "full-auto"}, {"invalid", "safe"}} {
		if got := lessPermissiveMode(modes[0], modes[1]); got != "ask" {
			t.Errorf("approval_mode for %q and %q = %s", modes[0], modes[1], got)
		}
	}
}

func TestFollowUpIsolatedQueueIsBoundToWorkspaceAndIsolation(t *testing.T) {
	ctx := t.Context()
	p := &followUpProvider{entered: make(chan struct{}), release: make(chan struct{})}
	m, db, root := isolationManager(t, p)
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	source, err := m.StartMessage(ctx, session.ID, "one", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	<-p.entered
	item := storage.FollowUp{ID: "next", RunID: source.Run.ID, SessionID: session.ID, Mode: "next", Content: "two"}
	for _, other := range []*Manager{{Store: db, Workspace: t.TempDir(), Worktree: true}, {Store: db, Workspace: root}} {
		if _, err := other.SubmitFollowUp(ctx, item); !domain.IsCode(err, domain.CodeConflict) {
			t.Fatalf("wrong workspace or isolation accepted: %v", err)
		}
	}
	if _, err := m.SubmitFollowUp(ctx, item); err != nil {
		t.Fatal(err)
	}
	close(p.release)
	waitDone(t, source)
	q, err := m.dispatchNext(ctx, nil)
	if err != nil || q == nil {
		t.Fatalf("dispatch: %+v %v", q, err)
	}
	waitDone(t, q)
	if q.Run.WorktreePath == source.Run.WorktreePath || q.Run.WorktreePath != filepath.Join(root, ".cloud-harness", "worktrees", q.Run.ID) {
		t.Fatalf("unexpected worktree %s", q.Run.WorktreePath)
	}
}

// A stale model selection must be visible to the user and cannot fall back to
// a different provider or consume a fresh turn.
func TestFollowUpUnavailablePinnedModelFailsOnce(t *testing.T) {
	ctx := t.Context()
	p := &followUpProvider{entered: make(chan struct{}), release: make(chan struct{})}
	m, session := backgroundManager(t, p)
	m.SkipPlanner = true
	source, err := m.StartMessage(ctx, session.ID, "one", RunOptions{ModelID: "old", Model: "previous"})
	if err != nil {
		t.Fatal(err)
	}
	<-p.entered
	item := storage.FollowUp{SessionID: session.ID, RunID: source.Run.ID, ID: "next", Mode: "next", Content: "two"}
	if _, err := m.SubmitFollowUp(ctx, item); err != nil {
		t.Fatal(err)
	}
	close(p.release)
	waitDone(t, source)
	q, err := m.dispatchNext(ctx, func(opts RunOptions) error {
		if opts.ModelID != "old" || opts.Model != "previous" {
			t.Fatalf("stale options: %+v", opts)
		}
		return domain.E(domain.CodeProviderConfig, "removed")
	})
	if q != nil || !domain.IsCode(err, domain.CodeProviderConfig) {
		t.Fatalf("invalid dispatch: %+v %v", q, err)
	}
	if q, err := m.dispatchNext(ctx, nil); q != nil || err != nil {
		t.Fatalf("replayed failed item: %+v %v", q, err)
	}
	rows, err := m.Store.ListFollowUps(ctx, session.ID)
	if err != nil || len(rows) != 1 || rows[0].Status != "failed" || rows[0].Detail == "" {
		t.Fatalf("failure not visible: %+v %v", rows, err)
	}
}

func TestQueuedTurnRetainsSessionOwnedWorkspace(t *testing.T) {
	ctx := t.Context()
	p := &followUpProvider{entered: make(chan struct{}), release: make(chan struct{})}
	m, db, root := isolationManager(t, p)
	m.Worktree = false
	session := testIsolatedSession(t, m)
	source, err := m.StartMessage(ctx, session.ID, "first", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	<-p.entered
	item := storage.FollowUp{ID: "second", RunID: source.Run.ID, SessionID: session.ID, Mode: "next", Content: "continue here"}
	_, err = m.SubmitFollowUp(ctx, item)
	close(p.release)
	waitDone(t, source)
	if err != nil {
		t.Fatal(err)
	}
	restarted := &Manager{Store: db, Workspace: root, Provider: p, Broker: m.Broker, SkipPlanner: true}
	next, err := restarted.dispatchNext(ctx, nil)
	if err != nil || next == nil {
		t.Fatalf("dispatch: %v", err)
	}
	waitDone(t, next)
	if next.Run.WorktreePath != session.Worktree.Path || next.Run.WorktreeOwner() != session.ID {
		t.Fatalf("queue binding changed: %+v", next.Run)
	}
	repeat, err := restarted.dispatchNext(ctx, nil)
	if repeat != nil || err != nil {
		t.Fatalf("replayed: %+v %v", repeat, err)
	}
}
