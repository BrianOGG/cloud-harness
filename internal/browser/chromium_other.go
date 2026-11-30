//go:build !linux

package browser

import "syscall"

func chromiumSysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{} }
