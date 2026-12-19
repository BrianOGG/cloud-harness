// Package childproc manages bounded lifetimes for supervised commands.
package childproc

import (
	"os/exec"
	"time"
)

// Configure must run before Start, including for sandbox trampolines.
func Configure(cmd *exec.Cmd) {
	configureGroup(cmd)
	if cmd.Cancel != nil {
		cmd.Cancel = func() error { return Kill(cmd) }
	}
	cmd.WaitDelay = 250 * time.Millisecond
}
