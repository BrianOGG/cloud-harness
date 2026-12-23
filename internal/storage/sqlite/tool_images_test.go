package sqlite

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func commitImageFixture(t *testing.T, db *DB) (storage.Run, domain.Invocation, storage.ToolImageArtifact) {
	t.Helper()
	ctx := context.Background()
	db.SetToolImageRoot(t.TempDir())
	old := time.Now().Add(-48 * time.Hour).UTC()
	if err := db.CreateSession(ctx, storage.Session{ID: "ses_image", CreatedAt: old, UpdatedAt: old}); err != nil {
		t.Fatal(err)
	}
	run := storage.Run{ID: "run_image", SessionID: "ses_image", Status: domain.RunCompleted, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: old, UpdatedAt: old}
	if err := db.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	inv := domain.Invocation{ID: "inv_image", Ordinal: 0, ProviderCallID: "call_image", Name: "browser_screenshot", Arguments: json.RawMessage(`{}`), Class: domain.ActionExecute, Status: domain.InvPending}
	if err := db.SaveBatch(ctx, storage.StoredBatch{ID: "bat_image", RunID: run.ID, Status: domain.BatchOpen, Action: domain.ActionExecute, Invocations: []domain.Invocation{inv}}); err != nil {
		t.Fatal(err)
	}
	artifact, err := db.StageToolImage(ctx, run.ID, inv.ID, storage.ToolImageInput{MediaType: "image/png", Data: testPNG(t), Width: 1, Height: 1})
	if err != nil {
		t.Fatal(err)
	}
	inv.Status = domain.InvSucceeded
	inv.Dispatched = true
	inv.Result = &domain.CallResult{OK: true, Data: json.RawMessage(`{"ok":true,"image_persisted":true}`)}
	err = db.CommitInvocation(ctx, run.ID, inv, 1, storage.Event{Type: "invocation.SUCCEEDED", Payload: json.RawMessage(`{}`), Persistent: true, CreatedAt: time.Now().UTC()}, artifact)
	if err != nil {
		t.Fatal(err)
	}
	return run, inv, artifact
}

func TestToolImageArtifactFileMetadataReadAndPrune(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	run, _, artifact := commitImageFixture(t, db)
	if _, err := os.Stat(artifact.Path); err != nil {
		t.Fatalf("artifact file was not written: %v", err)
	}
	if filepath.IsAbs(artifact.Path) && strings.Contains(artifact.Path, string(filepath.Separator)+".cloud-harness"+string(filepath.Separator)) {
		t.Fatalf("artifact path is inside a harness workspace control directory: %s", artifact.Path)
	}
	for _, ref := range []string{artifact.ID, artifact.SHA256} {
		meta, data, err := db.ReadToolImage(ctx, run.ID, ref)
		if err != nil || !bytes.Equal(data, testPNG(t)) || meta.ID != artifact.ID || meta.Width != 1 || meta.Height != 1 || meta.SizeBytes != len(data) {
			t.Fatalf("ReadToolImage(%s) meta=%+v bytes=%d err=%v", ref, meta, len(data), err)
		}
	}
	if _, _, err := db.ReadToolImage(ctx, "run_other", artifact.ID); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("cross-run read err=%v, want not_found", err)
	}
	var result string
	if err := db.sql.QueryRowContext(ctx, `SELECT result_json FROM tool_invocations WHERE id='inv_image'`).Scan(&result); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result, base64.StdEncoding.EncodeToString(testPNG(t))) {
		t.Fatalf("result_json contains image bytes: %s", result)
	}
	if _, err := db.PruneRuns(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(artifact.Path); !os.IsNotExist(err) {
		t.Fatalf("artifact file survived prune: stat err=%v", err)
	}
}

func TestToolImageCleanupRetriesAfterCommit(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	_, _, a := commitImageFixture(t, db)
	// Simulate a process exit immediately after metadata deletion.
	if _, err := db.sql.ExecContext(ctx, "DELETE FROM tool_image_artifacts WHERE id=?", a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.Path); err != nil {
		t.Fatal(err)
	}
	db.cleanupImages(ctx)
	if _, err := os.Stat(a.Path); !os.IsNotExist(err) {
		t.Fatalf("file survived cleanup: %v", err)
	}
	var count int
	if err := db.sql.QueryRowContext(ctx, "SELECT COUNT(*) FROM tool_image_cleanup").Scan(&count); err != nil || count != 0 {
		t.Fatalf("queued=%d, err=%v", count, err)
	}
}

func TestStageToolImageHonorsImageLimit(t *testing.T) {
	db := openTest(t)
	db.SetToolImageRoot(t.TempDir())
	_, err := db.StageToolImage(context.Background(), "run_image", "inv_image", storage.ToolImageInput{MediaType: "image/png", Data: make([]byte, provider.MaxImageBytes+1), Width: 1, Height: 1})
	if !domain.IsCode(err, domain.CodeResourceLimit) {
		t.Fatalf("oversize err=%v, want resource_limit", err)
	}
}

func TestToolImageCleanupReclaimsOnlyExpiredUncommittedStages(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("CLOUD_HARNESS_CONFIG", filepath.Join(dir, "config", "harness.json"))
	dbPath := filepath.Join(dir, "db.sqlite")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	run, _, committed := commitImageFixture(t, db)
	root := filepath.Dir(filepath.Dir(committed.Path))
	png := storage.ToolImageInput{MediaType: "image/png", Data: testPNG(t), Width: 1, Height: 1}

	// Ensure an invocation's stale mixed result cannot physically remove
	// an artifact that another observation already sees committed.
	if err := db.RemoveStagedToolImage(ctx, committed); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.ReadToolImage(ctx, run.ID, committed.ID); err != nil {
		t.Fatalf("rollback removed a committed image: %v", err)
	}

	// One stage left after final rename and one left before final rename.
	db.now = func() time.Time { return time.Now().Add(-2 * toolImageStageGrace) }
	oldFinal, err := db.StageToolImage(ctx, "run_old", "inv_old_final", png)
	if err != nil {
		t.Fatal(err)
	}
	oldTemp, err := db.StageToolImage(ctx, "run_old", "inv_old_temp", png)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(oldTemp.Path, artifactTempName(oldTemp.Path)); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	active := storage.Run{ID: "run_active", SessionID: run.SessionID, Status: domain.RunRunning, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.CreateRun(ctx, active); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AcquireLease(ctx, active.ID, "fixture-worker", now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	leased, err := db.StageToolImage(ctx, active.ID, "inv_leased", png)
	if err != nil {
		t.Fatal(err)
	}
	db.now = time.Now
	fresh, err := db.StageToolImage(ctx, "run_fresh", "inv_fresh", png)
	if err != nil {
		t.Fatal(err)
	}

	// Another DB uses the same image root but owns independent stage keys.
	other, err := Open(ctx, filepath.Join(dir, "other.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.SetToolImageRoot(root)
	other.now = func() time.Time { return time.Now().Add(-2 * toolImageStageGrace) }
	foreign, err := other.StageToolImage(ctx, "run_other", "inv_other", png)
	if err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetToolImageRoot(root)
	db.cleanupImages(ctx)
	for _, path := range []string{oldFinal.Path, artifactTempName(oldTemp.Path)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("abandoned stage still exists: %v", err)
		}
	}
	for _, path := range []string{committed.Path, fresh.Path, leased.Path, foreign.Path} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("cleanup removed live or foreign data: %v", err)
		}
	}
}
