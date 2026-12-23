package pager

import (
	"errors"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var procMoveFileEx = kernel32.NewProc("MoveFileExW")

const (
	movefileWriteThrough = 0x8

	errorSharingViolation syscall.Errno = 32
)

// openFile opens a file that already exists. While another program is renaming
// it (like publish) or scanning it (like an antivirus), Windows does not let it
// be opened. That usually takes a moment, but on a busy machine half a second has
// not been enough: it is retried for three.
func openFile(path string, flag int) (*os.File, error) {
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
		f, err := os.OpenFile(path, flag, 0)
		if !errors.Is(err, errorSharingViolation) || time.Now().After(deadline) {
			return f, err
		}
	}
}

// publish gives tmp the name path, and fails if path already exists. On Windows
// it cannot be done with a link as elsewhere: if somebody opened path right
// away, tmp could no longer be deleted, because it is the same file. On the
// other hand, here a file can be renamed without overwriting anything.
func publish(tmp, path string) error {
	fail := func(err error) error { return &os.LinkError{Op: "rename", Old: tmp, New: path, Err: err} }
	from, err := syscall.UTF16PtrFromString(tmp)
	if err != nil {
		return fail(err)
	}
	to, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return fail(err)
	}
	ok, _, err := procMoveFileEx.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), movefileWriteThrough)
	if ok == 0 {
		return fail(err)
	}
	return nil
}
