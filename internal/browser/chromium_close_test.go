package browser

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestChromiumCloseHelperProcess(t *testing.T) {
	if os.Getenv("CLOUD_HARNESS_BROWSER_CLOSE_HELPER") != "1" {
		return
	}
	time.Sleep(time.Minute)
}

func TestChromiumRuntimeCloseCleansChildAndProfile(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestChromiumCloseHelperProcess$")
	cmd.Env = append(os.Environ(), "CLOUD_HARNESS_BROWSER_CLOSE_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	processDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(processDone)
	}()

	dir := t.TempDir()
	profile := filepath.Join(dir, "profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "state"), []byte("session state"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := &chromiumRuntime{
		cmd: cmd, dir: dir, processDone: processDone, done: make(chan struct{}),
		waiters: map[string][]chan struct{}{}, listeners: map[chan Frame]struct{}{},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Force the immediate child-kill path instead of the graceful CDP wait.
	if err := rt.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rt.Close(ctx); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	select {
	case <-processDone:
	default:
		t.Fatal("child process is still running after Close")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("profile directory remains after Close: %v", err)
	}
}
