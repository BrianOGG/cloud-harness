package snapshot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

func TestSelectPatchHunks(t *testing.T) {
	patch := []byte("diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -1 +1 @@\n-a\n+b\n@@ -5 +5 @@\n-c\n+d\n")
	got, err := selectPatchHunks(patch, []int{1})
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	if !strings.Contains(text, "diff --git") || strings.Contains(text, "-a") || !strings.Contains(text, "-c") {
		t.Fatalf("selected patch %q", text)
	}
	if _, err := selectPatchHunks(patch, []int{}); err == nil {
		t.Fatal("empty selection accepted")
	}
	if _, err := selectPatchHunks(patch, []int{2}); err == nil {
		t.Fatal("out-of-range hunk accepted")
	}
}

func TestRestoreReviewedHunksRevertsOnlySelectedChange(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	if err := os.Mkdir(workspace, 0755); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(ctx, filepath.Join(root, "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	snap, err := Open(workspace, db)
	if err != nil {
		t.Fatal(err)
	}

	lines := make([]string, 0, 30)
	for i := 1; i <= 30; i++ {
		lines = append(lines, fmt.Sprintf("line %02d", i))
	}
	writeWorkspaceFile(t, workspace, "target.txt", []byte(strings.Join(lines, "\n")+"\n"))
	before, err := snap.Snapshot(ctx, "run_test/before")
	if err != nil {
		t.Fatal(err)
	}
	changed := make([]string, 0, len(lines))
	for index, line := range lines {
		if index == 24 {
			continue
		}
		changed = append(changed, line)
		if index == 2 {
			changed = append(changed, "first inserted")
		}
	}
	writeWorkspaceFile(t, workspace, "target.txt", []byte(strings.Join(changed, "\n")+"\n"))
	after, err := snap.Snapshot(ctx, "run_test/after")
	if err != nil {
		t.Fatal(err)
	}
	pair := BatchPair{Before: before, After: after}

	if _, err := snap.RestoreReviewedHunks(ctx, pair, "target.txt", []int{0}, func(fn func() error) error { return fn() }); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(workspace, "target.txt"))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(got) != 29 || got[2] != "line 03" || got[3] != "line 04" || got[24] != "line 26" {
		t.Fatalf("partial restore len=%d line3=%q line4=%q line25-position=%q", len(got), got[2], got[3], got[24])
	}
	if _, err := snap.RestoreReviewedHunks(ctx, pair, "target.txt", []int{1}, func(fn func() error) error { return fn() }); err == nil {
		t.Fatal("second restore accepted a live file that no longer matches the reviewed after snapshot")
	}
}
