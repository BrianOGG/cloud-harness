//go:build !linux && !darwin

package transport

import (
	"os"
	"os/exec"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func startShellPTY(_ string, _ string, _ []string, _, _ int) (*os.File, *exec.Cmd, error) {
	return nil, nil, domain.E(domain.CodeNotImplemented, "当前操作系统暂不支持交互式 PTY 终端")
}

func setPTYWinsize(_ *os.File, _, _ int) error { return nil }

func terminateShellProcess(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

const ptySupported = false
