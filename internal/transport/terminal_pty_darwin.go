//go:build darwin

package transport

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func openDarwinPTY(cols, rows int) (master *os.File, slave *os.File, err error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}
	master = os.NewFile(uintptr(fd), "/dev/ptmx")
	if err := unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0); err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("TIOCPTYGRANT: %w", err)
	}
	if err := unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0); err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("TIOCPTYUNLK: %w", err)
	}
	var name [128]byte
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))); errno != 0 {
		_ = master.Close()
		return nil, nil, fmt.Errorf("TIOCPTYGNAME: %w", errno)
	}
	path := string(name[:bytes.IndexByte(name[:], 0)])
	slaveFd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("open %s: %w", path, err)
	}
	_ = setPTYWinsize(master, cols, rows)
	return master, os.NewFile(uintptr(slaveFd), path), nil
}

func startShellPTY(shell, dir string, env []string, cols, rows int) (*os.File, *exec.Cmd, error) {
	master, slave, err := openDarwinPTY(cols, rows)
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
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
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
	return unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
}

func terminateShellProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	// A reaped shell has given up its pid, which may now name another group. The kernel cannot
	// tell the two apart, so ask the runtime, which records the Wait.
	alive := func() bool { return cmd.Process.Signal(syscall.Signal(0)) == nil }
	if !alive() {
		return
	}
	// Setsid makes the shell's pgid equal its pid. The shell passes the hangup on to its
	// background jobs, which sit in their own groups, so it gets a moment before the kill.
	_ = syscall.Kill(-pid, syscall.SIGHUP)
	for deadline := time.Now().Add(500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if !alive() {
			return
		}
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

const ptySupported = true
