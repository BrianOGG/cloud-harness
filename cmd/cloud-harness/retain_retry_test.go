package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	workspacesnapshot "github.com/BrianOGG/cloud-harness/internal/snapshot"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

func TestRetainRetriesAfterWorkspaceReturnsOrRefsAlreadyWentAway(t *testing.T) {
	ctx := context.Background()
	for _, alreadyReclaimed := range []bool{false, true} {
		name := "workspace-unavailable"
		if alreadyReclaimed {
			name = "interrupted-before-ack"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			workspace := filepath.Join(root, "workspace")
			if err := os.Mkdir(workspace, 0o700); err != nil {
				t.Fatal(err)
			}
			database := filepath.Join(root, "harness.db")
			db, err := sqlite.Open(ctx, database)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			snapper, err := workspacesnapshot.Open(workspace, db)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(workspace, "note.txt")
			if err := os.WriteFile(path, []byte("only in expired test snapshot"), 0o600); err != nil {
				t.Fatal(err)
			}
			expired, err := snapper.Snapshot(ctx, "run_missing/batch-1/pre")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("preserve this newer snapshot"), 0o600); err != nil {
				t.Fatal(err)
			}
			keep, err := snapper.Snapshot(ctx, "manual/keep")
			if err != nil {
				t.Fatal(err)
			}
			away := workspace + "-away"
			if err := os.Rename(workspace, away); err != nil {
				t.Fatal(err)
			}
			// Keep the CLI's selected workspace valid; only the stored snapshot
			// workspace is temporarily unavailable.
			var stdout, stderr bytes.Buffer
			args := []string{"retain", "--prune-runs-days", "7", "--db", database, "--workspace", root}
			if rc := MainWithIO(args, nil, &stdout, &stderr); rc != 0 {
				t.Fatalf("retain exit=%d: %s", rc, stderr.String())
			}
			initial := decodeM9RetainReport(t, stdout.Bytes())
			if initial.SnapshotsDeleted != 1 || initial.ReclamationFailures != 1 {
				t.Fatalf("first retain = %+v", initial)
			}
			pending, err := db.PendingSnapshotReclamation(ctx)
			if err != nil || len(pending) != 1 || pending[0].ID != expired.ID {
				t.Fatalf("pending = %+v, %v", pending, err)
			}
			if err := os.Rename(away, workspace); err != nil {
				t.Fatal(err)
			}
			if alreadyReclaimed {
				// Simulate a restart after Git GC but before the DB acknowledgment.
				if _, err := workspacesnapshot.ReclaimWorkspaceSnapshotObjects(ctx, workspace, expired.WorkspaceID, []storage.WorkspaceSnapshot{expired}, false); err != nil {
					t.Fatal(err)
				}
			}
			stdout.Reset()
			stderr.Reset()
			if rc := MainWithIO(append(args, "--dry-run"), nil, &stdout, &stderr); rc != 0 {
				t.Fatalf("retry preview exit=%d: %s", rc, stderr.String())
			}
			if preview := decodeM9RetainReport(t, stdout.Bytes()); preview.SnapshotsToDelete != 0 || preview.AffectedWorkspaces != 1 {
				t.Fatalf("retry preview = %+v", preview)
			}
			if pending, err := db.PendingSnapshotReclamation(ctx); err != nil || len(pending) != 1 {
				t.Fatalf("dry-run consumed pending refs: %+v, %v", pending, err)
			}
			stdout.Reset()
			stderr.Reset()
			if rc := MainWithIO(args, nil, &stdout, &stderr); rc != 0 {
				t.Fatalf("retry exit=%d: %s", rc, stderr.String())
			}
			retry := decodeM9RetainReport(t, stdout.Bytes())
			if retry.SnapshotsDeleted != 0 || retry.ReclaimedWorkspaces != 1 || retry.ReclamationFailures != 0 {
				t.Fatalf("retry retain = %+v, %s", retry, stderr.String())
			}
			if pending, err := db.PendingSnapshotReclamation(ctx); err != nil || len(pending) != 0 {
				t.Fatalf("unexpected queue after retry: %+v, %v", pending, err)
			}
			shadow := filepath.Join(workspace, ".cloud-harness", "snapshots", keep.WorkspaceID)
			assertGitObjectMissing(t, workspace, shadow, expired.TreeOID)
			assertGitObjectExists(t, workspace, shadow, keep.TreeOID)
		})
	}
}
