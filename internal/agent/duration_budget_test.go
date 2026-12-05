package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

type durationTestProvider struct {
	*provider.Mock
	after func(call int)
}

func (p *durationTestProvider) Complete(ctx context.Context, req provider.Request) (domain.ModelResponse, error) {
	resp, err := p.Mock.Complete(ctx, req)
	if p.after != nil {
		p.after(len(p.Mock.Requests))
	}
	return resp, err
}

func setDurationTestBudget(m *Manager, maxDurationSec int) {
	m.UseBudget = true
	m.InitialBudget = domain.DefaultBudget()
	m.InitialBudget.MaxDurationSec = maxDurationSec
	m.SkipPlanner = true
	m.LeaseFor = 2 * time.Hour
}

func TestRunDurationDefaultUnlimitedAndModelBoundary(t *testing.T) {
	for _, tc := range []struct {
		name       string
		maxSeconds int
		advance    time.Duration
		wantStatus domain.RunStatus
		wantCalls  int
		wantUsed   int
	}{
		{name: "default unlimited", maxSeconds: 0, advance: time.Hour, wantStatus: domain.RunCompleted, wantCalls: 2, wantUsed: 2},
		{name: "finite blocks next model", maxSeconds: 10, advance: 11 * time.Second, wantStatus: domain.RunWaiting, wantCalls: 1, wantUsed: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := &provider.Mock{Responses: []domain.ModelResponse{
				toolResp(domain.ToolCall{ProviderCallID: "tick-1", Name: "tick", Arguments: json.RawMessage(`{}`)}),
				textOnly("done"),
			}}
			m, db, _ := testManager(t, mock)
			now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
			m.Now = func() time.Time { return now }
			setDurationTestBudget(m, tc.maxSeconds)
			ticks := 0
			if err := m.Broker.Register(tools.Spec{
				Name: "tick", Readonly: true, Idempotent: true, SideEffectClass: "none",
				Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
					ticks++
					now = now.Add(tc.advance)
					return json.RawMessage(`{"tick":true}`), nil
				},
			}); err != nil {
				t.Fatal(err)
			}
			m.Grants = []domain.Grant{{ID: "grd_tick", Subject: "harness", Tool: "tick", Op: "call", State: "active"}}
			m.Provider = &durationTestProvider{Mock: mock}
			ses, err := m.CreateSession(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			run, err := m.RunMessage(context.Background(), ses.ID, "advance the clock")
			if err != nil {
				t.Fatal(err)
			}
			if run.Status != tc.wantStatus || len(mock.Requests) != tc.wantCalls || ticks != 1 || run.Budget.UsedModelCalls != tc.wantUsed {
				t.Fatalf("run=%+v requests=%d ticks=%d", run, len(mock.Requests), ticks)
			}
			if tc.wantStatus == domain.RunWaiting {
				if run.WaitReason != domain.WaitBudget || run.Error == nil || run.Error.LimitKind != domain.LimitDuration {
					t.Fatalf("duration wait = %+v", run)
				}
				if _, err := db.LatestCheckpoint(context.Background(), run.ID); err != nil {
					t.Fatalf("duration wait has no checkpoint: %v", err)
				}
			}
		})
	}
}

func TestRunDurationBlocksToolAndChildBeforeDispatch(t *testing.T) {
	for _, tc := range []struct {
		name string
		tool string
		args json.RawMessage
	}{
		{name: "tool", tool: "write_file", args: json.RawMessage(`{"path":"out.txt","content":"must not write"}`)},
		{name: "child", tool: domain.ToolDelegateTask, args: json.RawMessage(`{"goal":"must not start"}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := &provider.Mock{Responses: []domain.ModelResponse{
				toolResp(domain.ToolCall{ProviderCallID: "blocked-1", Name: tc.tool, Arguments: tc.args}),
				textOnly("should not be requested"),
			}}
			m, db, root := testManager(t, mock)
			now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
			m.Now = func() time.Time { return now }
			setDurationTestBudget(m, 10)
			m.Provider = &durationTestProvider{Mock: mock, after: func(call int) {
				if call == 1 {
					now = now.Add(11 * time.Second)
				}
			}}
			ses, err := m.CreateSession(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			run, err := m.RunMessage(context.Background(), ses.ID, "block new work")
			if err != nil {
				t.Fatal(err)
			}
			if run.Status != domain.RunWaiting || run.WaitReason != domain.WaitBudget || run.Error == nil || run.Error.LimitKind != domain.LimitDuration {
				t.Fatalf("run = %+v", run)
			}
			if len(mock.Requests) != 1 || run.Budget.UsedToolCalls != 0 || run.Budget.UsedChildRuns != 0 {
				t.Fatalf("work started after deadline: requests=%d budget=%+v", len(mock.Requests), run.Budget)
			}
			if _, err := os.Stat(filepath.Join(root, "out.txt")); !os.IsNotExist(err) {
				t.Fatalf("tool side effect exists: %v", err)
			}
			runs, err := db.ListRuns(context.Background(), ses.ID)
			if err != nil || len(runs) != 1 || runs[0].ID != run.ID {
				t.Fatalf("child started after deadline: runs=%+v err=%v", runs, err)
			}
			if _, err := db.LatestCheckpoint(context.Background(), run.ID); err != nil {
				t.Fatalf("duration wait has no checkpoint: %v", err)
			}
		})
	}
}

func TestTerminalRunDurationCheckSurvivesDetachedBackgroundContext(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{textOnly("done")}}
	m, _, _ := testManager(t, mock)
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return now }
	setDurationTestBudget(m, 10)
	ctx := context.Background()
	ses, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(ctx, ses.ID, "finish")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.RunCompleted {
		t.Fatalf("run = %+v", run)
	}
	executionCtx, cancel := context.WithCancel(context.Background())
	guarded := m.withRunDurationGuard(executionCtx, run.ID)
	if err := m.requireRunDuration(guarded, run.ID); err != nil {
		t.Fatal(err)
	}
	cancel()
	now = now.Add(11 * time.Second)
	// Background summaries use context.WithoutCancel, which keeps the execution
	// checker value after the execution context itself is cancelled.
	jobCtx := context.WithoutCancel(guarded)
	if err := m.requireRunDuration(jobCtx, run.ID); err != nil {
		t.Fatalf("terminal run background preflight = %v", err)
	}
}

func TestRunDurationExtensionOnlyResumesWithoutResettingUsage(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "write-1", Name: "write_file", Arguments: json.RawMessage(`{"path":"out.txt","content":"later"}`)}),
		textOnly("resumed"),
	}}
	m, db, _ := testManager(t, mock)
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return now }
	setDurationTestBudget(m, 10)
	m.Provider = &durationTestProvider{Mock: mock, after: func(call int) {
		if call == 1 {
			now = now.Add(11 * time.Second)
		}
	}}
	ctx := context.Background()
	ses, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := m.RunMessage(ctx, ses.ID, "wait for duration")
	if err != nil {
		t.Fatal(err)
	}
	if waiting.Status != domain.RunWaiting || waiting.Budget.UsedModelCalls != 1 {
		t.Fatalf("initial run = %+v", waiting)
	}
	createdAt := waiting.CreatedAt
	// Time spent WAITING is part of the same wall-clock budget.
	now = now.Add(5 * time.Second)
	refused, err := m.Resume(ctx, waiting.ID, ResumeInput{ExtraDurationSec: 1})
	if !domain.IsCode(err, domain.CodeBudget) || refused.Status != domain.RunWaiting || refused.Budget.MaxDurationSec != 10 {
		t.Fatalf("insufficient extension changed run: %+v %v", refused, err)
	}
	resumed, err := m.Resume(ctx, waiting.ID, ResumeInput{ExtraDurationSec: 10})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.ID != waiting.ID || resumed.Status != domain.RunCompleted || !resumed.CreatedAt.Equal(createdAt) {
		t.Fatalf("resume replaced or reset run: %+v", resumed)
	}
	if resumed.Budget.MaxDurationSec != 20 || resumed.Budget.UsedModelCalls != 2 || resumed.Budget.UsedToolCalls != 0 {
		t.Fatalf("budget after duration-only resume = %+v", resumed.Budget)
	}
	if len(mock.Requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(mock.Requests))
	}
	stored, err := db.GetRun(ctx, waiting.ID)
	if err != nil || stored.Budget != resumed.Budget || !stored.CreatedAt.Equal(createdAt) {
		t.Fatalf("stored run = %+v %v", stored, err)
	}
}

type cancelOnDurationCheckpointStore struct {
	storage.Store
	manager   *Manager
	once      sync.Once
	cancelErr error
}

func (s *cancelOnDurationCheckpointStore) CommitCheckpointAndTransition(ctx context.Context, next storage.Run, expected int64, ev storage.Event, checkpoint []byte) error {
	s.once.Do(func() {
		if next.Status == domain.RunWaiting && next.WaitReason == domain.WaitBudget {
			_, s.cancelErr = s.manager.Cancel(context.Background(), next.ID)
		}
	})
	return s.Store.CommitCheckpointAndTransition(ctx, next, expected, ev, checkpoint)
}

func TestRunDurationWaitRacesCancelWithoutOverwritingTerminalState(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "write-race", Name: "write_file", Arguments: json.RawMessage(`{"path":"out.txt","content":"no"}`)}),
		textOnly("unused"),
	}}
	m, db, _ := testManager(t, mock)
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return now }
	setDurationTestBudget(m, 10)
	wrapped := &cancelOnDurationCheckpointStore{Store: db, manager: m}
	m.Store = wrapped
	m.Provider = &durationTestProvider{Mock: mock, after: func(call int) {
		if call == 1 {
			now = now.Add(11 * time.Second)
		}
	}}
	ctx := context.Background()
	ses, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(ctx, ses.ID, "race cancellation")
	if err != nil {
		t.Fatalf("duration wait lost cancellation race: %v", err)
	}
	if wrapped.cancelErr != nil {
		t.Fatalf("concurrent cancel failed: %v", wrapped.cancelErr)
	}
	if run.Status != domain.RunCancelled || run.WaitReason != domain.WaitNone {
		t.Fatalf("terminal state overwritten: %+v", run)
	}
	stored, err := db.GetRun(ctx, run.ID)
	if err != nil || stored.Status != domain.RunCancelled || len(mock.Requests) != 1 {
		t.Fatalf("stored=%+v requests=%d err=%v", stored, len(mock.Requests), err)
	}
}
