//go:build !linux && !darwin

package tools

import (
	"os/exec"

	"github.com/BrianOGG/cloud-harness/internal/childproc"
)

// commandGuard runs one run_command process. Resource limits are enforced on
// Linux only, and control files are hidden from the command on Linux and macOS
// only; elsewhere the command runs as it did before either existed.
type commandGuard struct {
	cmd *exec.Cmd
}

func guardCommand(cmd *exec.Cmd, _ CommandLimits, _ string, _ bool) *commandGuard {
	childproc.Configure(cmd)
	return &commandGuard{cmd: cmd}
}

func warmCommandSandbox() {}

func (g *commandGuard) Run() (runErr error) {
	// Successful commands can deliberately leave a sandboxed server running.
	defer func() {
		if runErr != nil {
			childproc.Cleanup(g.cmd)
		}
	}()
	return g.cmd.Run()
}

func (g *commandGuard) limitHit(error, string) *limitHit { return nil }
