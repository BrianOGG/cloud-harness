//go:build linux

package browser

import (
	"syscall"
)

func chromiumSysProcAttr() *syscall.SysProcAttr {
	// A harness process exit must not leave an unsupervised browser behind.
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
}
