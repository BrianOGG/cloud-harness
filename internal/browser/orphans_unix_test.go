//go:build unix

package browser

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("BROWSER_ORPHAN_HELPER") == "1" {
		time.Sleep(time.Minute)
		return
	}
	os.Exit(m.Run())
}

func TestReapOrphansStopsOnlyBrowsersOfDeadOwners(t *testing.T) {
	base := t.TempDir()
	dead := exec.Command(os.Args[0])
	dead.Args = append(dead.Args, "-test.run=^$")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	deadOwner := dead.Process.Pid

	start := func(name string, owner int, marked bool) (*exec.Cmd, string) {
		t.Helper()
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Join(dir, "profile"), 0o700); err != nil {
			t.Fatal(err)
		}
		arg := "--user-data-dir=" + filepath.Join(dir, "profile")
		if !marked {
			arg = "--unrelated"
		}
		cmd := exec.Command(os.Args[0], arg)
		cmd.Env = append(os.Environ(), "BROWSER_ORPHAN_HELPER=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan struct{})
		go func() { _ = cmd.Wait(); close(exited) }()
		t.Cleanup(func() { _ = cmd.Process.Kill(); <-exited })
		if err := os.WriteFile(filepath.Join(dir, pidFileName), fmt.Appendf(nil, "%d %d\n", cmd.Process.Pid, owner), 0o600); err != nil {
			t.Fatal(err)
		}
		return cmd, dir
	}
	orphan, orphanDir := start("orphan", deadOwner, true)
	live, liveDir := start("live", os.Getppid(), true)
	// The recorded PID now belongs to an unrelated process.
	reused, reusedDir := start("reused", deadOwner, false)
	if err := os.MkdirAll(filepath.Join(base, "unrecorded"), 0o700); err != nil {
		t.Fatal(err)
	}

	ReapOrphans(base)

	gone := func(dir string) bool { _, err := os.Stat(dir); return os.IsNotExist(err) }
	// A killed child stays a zombie until reaped, so ask ps, not kill(0).
	running := func(cmd *exec.Cmd) bool {
		out, _ := exec.Command("ps", "-p", fmt.Sprint(cmd.Process.Pid), "-o", "stat=").Output()
		return len(out) > 0 && out[0] != 'Z'
	}
	if running(orphan) || !gone(orphanDir) {
		t.Fatalf("orphan survived: running=%v dir gone=%v", running(orphan), gone(orphanDir))
	}
	if !running(live) || gone(liveDir) {
		t.Fatal("a session owned by a live process was reaped")
	}
	if !running(reused) || !gone(reusedDir) {
		t.Fatalf("reused PID: running=%v dir gone=%v", running(reused), gone(reusedDir))
	}
	if gone(filepath.Join(base, "unrecorded")) {
		t.Fatal("a directory without a PID record was removed")
	}
}
