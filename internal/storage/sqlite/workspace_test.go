package sqlite

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestWorkspaceBackfillIdempotentAndSkipsWorktrees(t *testing.T) {
	db := openTest(t)
	def := t.TempDir()
	at := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	if err := db.CreateSession(t.Context(), storage.Session{ID: "plain", CreatedAt: at, UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateSession(t.Context(), storage.Session{ID: "isolated", CreatedAt: at, UpdatedAt: at, Worktree: &storage.SessionWorktree{BaseSHA: "base", Branch: "branch", Path: filepath.Join(t.TempDir(), "checkout"), State: "ready"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRun(t.Context(), storage.Run{ID: "run_plain", SessionID: "plain", CreatedAt: at, UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.BackfillWorkspacePaths(t.Context(), def); err != nil {
			t.Fatal(err)
		}
	}
	plain, err := db.GetSession(t.Context(), "plain")
	if err != nil || plain.WorkspacePath != def {
		t.Fatalf("plain %+v %v", plain, err)
	}
	isolated, err := db.GetSession(t.Context(), "isolated")
	if err != nil || isolated.WorkspacePath != "" {
		t.Fatalf("isolated backfilled %+v %v", isolated, err)
	}
	run, err := db.GetRun(t.Context(), "run_plain")
	if err != nil || run.WorkspacePath != def {
		t.Fatalf("run %+v %v", run, err)
	}
}

func TestRecentWorkspacePathsGroupsAndOrders(t *testing.T) {
	db := openTest(t)
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	for _, dir := range []string{a, b} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	for i, item := range []struct{ id, path string }{{"a1", a}, {"b1", b}, {"a2", a}} {
		if err := db.CreateSession(t.Context(), storage.Session{ID: item.id, WorkspacePath: item.path, CreatedAt: at, UpdatedAt: at.Add(time.Duration(i+1) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := db.RecentWorkspacePaths(t.Context(), 8)
	if err != nil || len(items) != 2 || items[0].Path != a || items[1].Path != b {
		t.Fatalf("recent %+v %v", items, err)
	}
}
