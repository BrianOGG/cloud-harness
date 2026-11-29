//go:build unix

package worktree

import (
	"os"
	"syscall"
)

const errLockBusy = syscall.EWOULDBLOCK

func openCheckoutLock(dir, name string) (*os.File, error) {
	if name == "main" {
		return os.Open(dir)
	}
	return namedLock(dir, name)
}

func tryCheckoutLock(f *os.File, exclusive bool) error {
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	return syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB)
}
