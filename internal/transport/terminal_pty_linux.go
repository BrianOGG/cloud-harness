//go:build linux

package transport

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func openLinuxPTY(cols, rows int) (master *os.File, slave *os.File, err error) {
	ptmxFd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}
	master = os.NewFile(uintptr(ptmxFd), "/dev/ptmx")
	cleanupMaster := true
	defer func() {
		if cleanupMaster {
			_ = master.Close()
		}
	}()

	ptyNum, err := unix.IoctlGetInt(ptmxFd, unix.TIOCGPTN)
	if err != nil {
		return nil, nil, fmt.Errorf("TIOCGPTN: %w", err)
	}
	if err := unix.IoctlSetPointerInt(ptmxFd, unix.TIOCSPTLCK, 0); err != nil {
		return nil, nil, fmt.Errorf("TIOCSPTLCK: %w", err)
	}
	ptsPath := fmt.Sprintf("/dev/pts/%d", ptyNum)
	slaveFd, err := unix.Open(ptsPath, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", ptsPath, err)
	}
	slave = os.NewFile(uintptr(slaveFd), ptsPath)

	_ = setPTYWinsize(master, cols, rows)
	cleanupMaster = false
	return master, slave, nil
}

func startShellPTY(shell, dir string, env []string, cols, rows int) (*os.File, *exec.Cmd, error) {
	master, slave, err := openLinuxPTY(cols, rows)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = slave.Close() }()

	cmd := exec.Command(shell)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}
	if err := cmd.Start(); err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	return master, cmd, nil
}

func setPTYWinsize(master *os.File, cols, rows int) error {
	if master == nil {
		return nil
	}
	ws := &unix.Winsize{
		Col: uint16(cols),
		Row: uint16(rows),
	}
	return unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, ws)
}

func terminateShellProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	// Signal the entire session process group first (setsid makes pgid == pid).
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

const ptySupported = true
