package main

import (
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestSessionWorktreeExcludedFromLegacyReclamation(t *testing.T) {
	root, db := lifecycleFixture(t)
	m := agent.Manager{Store: db, Provider: &mockprovider.Mock{}, Workspace: root, SkipPlanner: true}
	s, err := m.CreateIsolatedSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.RunMessage(t.Context(), s.ID, "session turn")
	if err != nil {
		t.Fatal(err)
	}
	legacy := lifecycleRun(t, root, db, "run_legacy", domain.RunCompleted)
	rows, err := reconcileWorktrees(t.Context(), root, []storage.Run{first, legacy})
	if err != nil || len(rows) != 1 || rows[0].RunID != legacy.ID || rows[0].Orphan != "" {
		t.Fatalf("legacy inventory: %+v %v", rows, err)
	}
	plan := planWorktreeReclamation(t.Context(), root, filepath.Join(root, config.DefaultDB), time.Now().Add(time.Hour))
	if len(plan) != 1 || plan[0].RunID != legacy.ID {
		t.Fatalf("reclamation selected session checkout: %+v", plan)
	}
}
