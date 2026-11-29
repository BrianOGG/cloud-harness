//go:build !linux && !darwin

package context

import (
	"errors"
	"os"
)

func publishBundle(parent *os.File, stage, name string, update bool) error {
	return errors.New("当前平台尚未支持原子目录发布")
}
