package agent

import (
	"context"
	"encoding/json"
	"errors"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

type failingCheckpointStore struct {
	storage.Store
	failErr error
	calls   int
}

func (s *failingCheckpointStore) CommitCheckpointAndTransition(ctx context.Context, next storage.Run, expectedVersion int64, ev storage.Event, checkpoint []byte) error {
	s.calls++
	if s.failErr != nil {
		return s.failErr
	}
	return s.Store.CommitCheckpointAndTransition(ctx, next, expectedVersion, ev, checkpoint)
}

func TestCommitCheckpointAndTransitionAtomicity(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{
			ProviderCallID: "w1", Name: "write_file",
			Arguments: json.RawMessage(`{"path":"notes.txt","content":"hello"}`),
		}),
	}}
	m, db, _ := testManager(t, mock)
	m.DisableSnapshots = true
	m.SkipPlanner = true

	// 1. Failing atomic checkpoint+transition must propagate error and leave run non-WAITING.
	wrapped := &failingCheckpointStore{Store: db, failErr: errors.New("disk full on checkpoint")}
	m.Store = wrapped
	ses, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, runErr := m.RunMessage(ctx, ses.ID, "write notes.txt")
	if runErr == nil || !strings.Contains(runErr.Error(), "disk full on checkpoint") {
		t.Fatalf("expected checkpoint transition error, got %v", runErr)
	}
	if wrapped.calls != 1 {
		t.Fatalf("expected 1 CommitCheckpointAndTransition call, got %d", wrapped.calls)
	}
	runs, err := db.ListRuns(ctx, ses.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if runs[0].Status == domain.RunWaiting {
		t.Fatalf("run entered WAITING despite failed checkpoint commit: %+v", runs[0])
	}

	// 2. SQLite-level version conflict must roll back checkpoint insert too (no orphan checkpoint).
	beforeRaw, err := db.LatestCheckpoint(ctx, runs[0].ID)
	if err != nil {
		t.Fatalf("expected initial checkpoint: %v", err)
	}
	staleNext := runs[0]
	staleNext.Status = domain.RunWaiting
	staleNext.WaitReason = domain.WaitApproval
	staleNext.UpdatedAt = time.Now().UTC()
	conflictErr := db.CommitCheckpointAndTransition(ctx, staleNext, runs[0].Version+99, storage.Event{
		Type: "run.WAITING", Persistent: true, CreatedAt: staleNext.UpdatedAt,
	}, []byte(`{"messages":[{"role":"user","content":"should-rollback"}]}`))
	if !domain.IsCode(conflictErr, domain.CodeConflict) {
		t.Fatalf("expected conflict error, got %v", conflictErr)
	}
	afterRaw, err := db.LatestCheckpoint(ctx, runs[0].ID)
	if err != nil {
		t.Fatalf("LatestCheckpoint after rollback: %v", err)
	}
	if string(afterRaw) != string(beforeRaw) || strings.Contains(string(afterRaw), "should-rollback") {
		t.Fatalf("orphan checkpoint leaked on version conflict: %s", string(afterRaw))
	}

	// 3. Successful atomic checkpoint+transition persists WAITING + matching checkpoint together.
	okErr := db.CommitCheckpointAndTransition(ctx, staleNext, runs[0].Version, storage.Event{
		Type: "run.WAITING", Persistent: true, CreatedAt: staleNext.UpdatedAt,
	}, []byte(`{"messages":[{"role":"user","content":"atomic-ok"}]}`))
	if okErr != nil {
		t.Fatalf("expected atomic commit to succeed, got %v", okErr)
	}
	updated, err := db.GetRun(ctx, runs[0].ID)
	if err != nil || updated.Status != domain.RunWaiting || updated.WaitReason != domain.WaitApproval {
		t.Fatalf("updated run=%+v err=%v", updated, err)
	}
	latest, err := db.LatestCheckpoint(ctx, runs[0].ID)
	if err != nil || !strings.Contains(string(latest), "atomic-ok") {
		t.Fatalf("latest checkpoint=%s err=%v", string(latest), err)
	}
}
