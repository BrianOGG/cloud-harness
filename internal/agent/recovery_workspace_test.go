package agent

import (
	"context"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	workspacesnapshot "github.com/BrianOGG/cloud-harness/internal/snapshot"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
	"github.com/BrianOGG/cloud-harness/internal/worktree"
)

type recoveryLeaseRecorder struct {
	*sqlite.DB
	leased []string
}

func (db *recoveryLeaseRecorder) AcquireLease(ctx context.Context, id, owner string, now, expires time.Time) (storage.Lease, error) {
	db.leased = append(db.leased, id)
	return db.DB.AcquireLease(ctx, id, owner, now, expires)
}

func TestRecoverExpiredOnlyUsesOwnedWorkspaces(t *testing.T) {
	local, db, _ := isolationManager(t, &mockprovider.Mock{})
	other, _, _ := isolationManager(t, &mockprovider.Mock{})
	recorder := &recoveryLeaseRecorder{DB: db}
	local.Store, other.Store = recorder, recorder
	ctx := t.Context()
	add := func(m *Manager, mode string) storage.Run {
		t.Helper()
		var s storage.Session
		var err error
		if mode == "session" {
			s, err = m.CreateIsolatedSession(ctx)
		} else {
			s, err = m.CreateSession(ctx)
		}
		if err != nil {
			t.Fatal(err)
		}
		run := storage.Run{ID: domain.NewID("run_"), SessionID: s.ID, Status: domain.RunRunning, Version: 1, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
		path := m.Workspace
		switch mode {
		case "session":
			path = s.Worktree.Path
			run.WorktreeBranch, run.WorktreeBaseSHA = s.Worktree.Branch, s.Worktree.BaseSHA
			run.WorktreePath = path
		case "run":
			info, err := worktree.Create(ctx, path, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			path = info.Path
			run.WorktreeBranch, run.WorktreeBaseSHA, run.WorktreePath = info.Branch, info.BaseSHA, info.Path
		}
		run.WorkspaceID, err = workspacesnapshot.WorkspaceIDForPath(path)
		if err != nil {
			t.Fatal(err)
		}
		if mode == "legacy" {
			run.WorkspaceID = ""
		}
		if err := db.CreateRun(ctx, run); err != nil {
			t.Fatal(err)
		}
		return run
	}
	child := func(parent storage.Run) storage.Run {
		t.Helper()
		run := storage.Run{ID: domain.NewID("run_"), ParentRunID: parent.ID, SessionID: parent.SessionID, WorkspaceID: parent.WorkspaceID, Status: domain.RunRunning, Version: 1, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
		if err := db.CreateRun(ctx, run); err != nil {
			t.Fatal(err)
		}
		return run
	}
	// Put foreign runs first. Encountering another project's isolated session
	// must not abort startup before eligible local runs have been recovered.
	for _, m := range []*Manager{other, local} {
		shared := add(m, "shared")
		perRun := add(m, "run")
		session := add(m, "session")
		delegate := child(session)
		add(m, "legacy")
		if m != local {
			continue
		}
		for _, mode := range []string{"run", "session"} {
			missing := add(m, mode)
			// The user removed this fixture's checkout while a run was stranded.
			if err := os.Rename(missing.WorktreePath, missing.WorktreePath+".away"); err != nil {
				t.Fatal(err)
			}
		}
		want := []string{shared.ID, perRun.ID, session.ID, delegate.ID}
		got, err := local.RecoverExpired(ctx)
		if err != nil {
			t.Fatalf("startup recovery: %v; leased %v", err, recorder.leased)
		}
		var ids []string
		for _, r := range got {
			ids = append(ids, r.ID)
		}
		slices.Sort(want)
		slices.Sort(ids)
		slices.Sort(recorder.leased)
		if !slices.Equal(ids, want) || !slices.Equal(recorder.leased, want) {
			t.Fatalf("recovered %v and leased %v; want only %v", ids, recorder.leased, want)
		}
	}
}
