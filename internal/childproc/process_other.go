//go:build !unix

package childproc

import "os/exec"

func configureGroup(*exec.Cmd) {}
func Cleanup(*exec.Cmd)        {}
func Kill(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
