package worktree

import (
	"os"
	"os/exec"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func TestSessionCheckoutLockedAcrossProcesses(t *testing.T) {
	if os.Getenv("CLOUD_HARNESS_TEST_SESSION_LOCK") == "1" {
		// The CLI may be invoked from the checkout with a relative workspace.
		unlock, err := LockCheckout(".", true)
		if err == nil {
			unlock()
			t.Fatal("competing process acquired checkout lock")
		}
		if !domain.IsCode(err, domain.CodeConflict) {
			t.Fatal(err)
		}
		return
	}
	root := testRepo(t)
	info, err := Create(t.Context(), root, "ses_lock_test")
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := LockCheckout(info.Path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^TestSessionCheckoutLockedAcrossProcesses$")
	cmd.Dir = info.Path
	cmd.Env = append(os.Environ(), "CLOUD_HARNESS_TEST_SESSION_LOCK=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
}
