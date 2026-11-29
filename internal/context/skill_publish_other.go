//go:build !linux && !darwin && !windows

package context

import (
	"errors"
	"os"
)

const bundleInstall = false
const bundleSwap = false

func publishBundle(parent *os.File, stage, name string, update bool) error {
	return errors.New("当前平台尚未支持原子目录发布")
}
