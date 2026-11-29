package context

import (
	"os"

	"golang.org/x/sys/unix"
)

const bundleInstall = true
const bundleSwap = true

func publishBundle(parent *os.File, stage, name string, update bool) error {
	flag := uint(unix.RENAME_NOREPLACE)
	if update {
		flag = unix.RENAME_EXCHANGE
	}
	fd := int(parent.Fd())
	return unix.Renameat2(fd, stage, fd, name, flag)
}
