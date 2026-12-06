package hooks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGoCheckDetectsRepeatedDirtyEditsWithoutMtimeChange(t *testing.T) {
	engine := engineFor(t)
	workspace := engine.Config.Workspace
	putFile(t, filepath.Join(workspace, "go.mod"), "module demo\n\ngo 1.20\n")
	file := filepath.Join(workspace, "demo.go")
	putFile(t, file, "package demo\nfunc F() { missingA() }\n")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	before, err := engine.SnapshotGo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	putFile(t, file, "package demo\nfunc F() { missingB() }\n")
	if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	result, err := engine.CheckGo(t.Context(), Input{}, before, nil, nil)
	if err != nil || !strings.Contains(result.Message, "missingB") || !strings.Contains(result.Message, "go vet") {
		t.Fatalf("dirty edit missed: %+v %v", result, err)
	}
	unchanged, err := engine.SnapshotGo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	result, err = engine.CheckGo(t.Context(), Input{}, unchanged, nil, nil)
	if err != nil || result.Message != "" {
		t.Fatalf("unchanged dirty file triggered check: %+v %v", result, err)
	}
}

func TestGoCheckSnapshotPhaseCancellationDoesNotCancelPostPhase(t *testing.T) {
	engine := engineFor(t)
	preCtx, cancelPre := context.WithCancel(t.Context())
	cancelPre()
	before, scanErr := engine.SnapshotGo(preCtx)
	if !errors.Is(scanErr, context.Canceled) {
		t.Fatalf("pre-phase cancellation = %v", scanErr)
	}

	var recorded Event
	var recordCtxErr error
	out, err := engine.CheckGo(t.Context(), Input{InvocationID: "inv_cancel"}, before, scanErr, func(ctx context.Context, event Event) error {
		recorded, recordCtxErr = event, ctx.Err()
		return nil
	})
	if err != nil || !out.Blocked || !recorded.Blocked || recorded.TimedOut || recordCtxErr != nil {
		t.Fatalf("post phase reused cancelled context: out=%+v event=%+v ctxErr=%v err=%v", out, recorded, recordCtxErr, err)
	}
}

func TestGoCheckPostPhaseDeadlineRemainsBlocking(t *testing.T) {
	engine := engineFor(t)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	var recorded Event
	out, err := engine.CheckGo(ctx, Input{InvocationID: "inv_deadline"}, nil, nil, func(_ context.Context, event Event) error {
		recorded = event
		return nil
	})
	if err != nil || !out.Blocked || !recorded.Blocked || !recorded.TimedOut || recorded.ExitCode != 2 {
		t.Fatalf("post-phase deadline semantics changed: out=%+v event=%+v err=%v", out, recorded, err)
	}
}

func TestGoCheckDoesNotFollowSymlinksOutsideWorkspace(t *testing.T) {
	engine := engineFor(t)
	outside := filepath.Join(t.TempDir(), "private.go")
	putFile(t, outside, "credential bytes")
	if err := os.Symlink(outside, filepath.Join(engine.Config.Workspace, "linked.go")); err != nil {
		t.Fatal(err)
	}
	snapshot, err := engine.SnapshotGo(t.Context())
	if err != nil || len(snapshot) != 0 {
		t.Fatalf("Go scan followed external symlink: %+v %v", snapshot, err)
	}
}

func TestGoCheckSkipsDependencyDirectories(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"pkg", "node_modules/dep", "vendor/example.com/dep", "web/node_modules/dep"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := New(&Config{Workspace: root}).SnapshotGo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snapshot[filepath.Join("pkg", "a.go")]; !ok || len(snapshot) != 1 {
		t.Fatalf("snapshot = %v, want only pkg/a.go", snapshot)
	}
}
