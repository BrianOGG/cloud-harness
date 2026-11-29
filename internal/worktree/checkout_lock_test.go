package worktree

import (
	"os"
	"os/exec"
	"path/filepath"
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

func TestSharedLinkedCheckoutWithGitUnavailable(t *testing.T) {
	root := testRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	testGit(t, root, "worktree", "add", "--detach", linked)
	admin := testGit(t, linked, "rev-parse", "--absolute-git-dir")
	relative, err := filepath.Rel(linked, admin)
	if err != nil {
		t.Fatal(err)
	}
	write(t, linked, ".git", "gitdir: "+relative+"\n")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(linked, alias); err != nil {
		t.Skip(err)
	}
	t.Setenv("PATH", t.TempDir())
	shared, err := LockCheckout(alias, false)
	if err != nil {
		t.Fatal(err)
	}
	defer shared()
	if unlock, err := LockCheckout(linked, true); err == nil {
		unlock()
		t.Fatal("exclusive lock ignored shared checkout")
	} else if !domain.IsCode(err, domain.CodeConflict) {
		t.Fatal(err)
	}
}

func TestSeparateGitDirCheckoutLocksAndRegistration(t *testing.T) {
	root := testRepo(t)
	common := filepath.Join(t.TempDir(), "separate git dir")
	testGit(t, root, "init", "-q", "--separate-git-dir", common)
	info, err := Create(t.Context(), root, "ses_separate")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root, info.Path} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			unlock, err := LockCheckout(path, false)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			competing, err := LockCheckout(path, true)
			if err == nil {
				competing()
				t.Fatal("exclusive lock acquired while shared lock held")
			}
			if !domain.IsCode(err, domain.CodeConflict) {
				t.Fatal(err)
			}
		})
	}
	if err := CheckRetained(t.Context(), root, info); err != nil {
		t.Errorf("registered session checkout: %v", err)
	}
	// The forward pointer, branch and common Git dir still match. Change
	// only the reverse registration and ensure the checkout is rejected.
	admin := testGit(t, info.Path, "rev-parse", "--absolute-git-dir")
	write(t, admin, "gitdir", filepath.Join(t.TempDir(), ".git")+"\n")
	if err := CheckRetained(t.Context(), root, info); err == nil {
		t.Fatal("accepted a checkout registered to a different path")
	}
}
