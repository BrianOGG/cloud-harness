package context

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const bundleInstall = true
const bundleSwap = false

// Use FILE_RENAME_INFORMATION relative to the pinned parent for both names.
// ReplaceIfExists stays false so concurrent manual or package installs win
// without being overwritten. Windows has no atomic two-directory exchange.
func publishBundle(parent *os.File, stage, name string, update bool) error {
	if update {
		return errors.New("此平台不支持原子更新已有技能包")
	}
	source, err := windows.NewNTUnicodeString(stage)
	if err != nil {
		return err
	}
	dest, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	parentHandle := windows.Handle(parent.Fd())
	defer runtime.KeepAlive(parent)
	attrs := windows.OBJECT_ATTRIBUTES{RootDirectory: parentHandle, ObjectName: source, Attributes: windows.OBJ_CASE_INSENSITIVE}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var h windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, windows.SYNCHRONIZE|windows.DELETE|windows.FILE_READ_ATTRIBUTES, &attrs, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		windows.FILE_DIRECTORY_FILE|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return skillConflict()
	}
	var rename struct {
		ReplaceIfExists byte
		RootDirectory   windows.Handle
		FileNameLength  uint32
		FileName        [256]uint16
	}
	if len(dest) > len(rename.FileName) {
		return fs.ErrInvalid
	}
	rename.RootDirectory = parentHandle
	rename.FileNameLength = uint32(2 * (len(dest) - 1))
	copy(rename.FileName[:], dest)
	err = windows.NtSetInformationFile(h, &status, (*byte)(unsafe.Pointer(&rename)), uint32(unsafe.Sizeof(rename)), windows.FileRenameInformation)
	if errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION) {
		return fs.ErrExist
	}
	return err
}
