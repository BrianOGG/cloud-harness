//go:build unix && !linux

package childproc

import "syscall"

func parentDeathSignal(*syscall.SysProcAttr) {}
