package context

import (
	"os"

	"golang.org/x/sys/unix"
)

const bundleInstall = true
const bundleSwap = true

func publishBundle(parent *os.File, stage, name string, update bool) error {
	flag := uint32(unix.RENAME_EXCL)
	if update {
		flag = unix.RENAME_SWAP
	}
	fd := int(parent.Fd())
	return unix.RenameatxNp(fd, stage, fd, name, flag)
}
