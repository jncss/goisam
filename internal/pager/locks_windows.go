package pager

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
	"unsafe"
)

func sharedSupported() error { return nil }

// lockShift moves all the locks forward: on Windows nobody else can read a
// locked range. It leaves them beyond the data, and also beyond the byte of
// lockFile (1<<62), which is before queueLock + lockShift.
const lockShift = 1 << 61

// locks locks bytes of the readers file and, those of the write turn, of the
// data file. LockFileEx locks belong to each handle, like the OFD ones of
// Linux.
type locks struct {
	f, data *os.File
	marked  bool // it has openLock
}

func openLocks(path string, mode os.FileMode, data *os.File) (*locks, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, mode)
	if err != nil {
		return nil, err
	}
	return &locks{f: f, data: data}, nil
}

func (l *locks) close() { l.f.Close() }

func (l *locks) file(off int64) *os.File {
	if isTurnLock(off) {
		return l.data
	}
	return l.f
}

func overlapped(off int64) *syscall.Overlapped {
	at := uint64(off) + lockShift
	return &syscall.Overlapped{Offset: uint32(at), OffsetHigh: uint32(at >> 32)}
}

// lock waits until it has the byte. The table is only held for a moment.
func (l *locks) lock(off int64) error { return l.poll(context.Background(), off, time.Time{}) }

func (l *locks) tryLock(off int64) (bool, error) {
	ok, _, err := procLockFileEx.Call(l.file(off).Fd(), lockfileFailImmediately|lockfileExclusiveLock, 0, 1, 0,
		uintptr(unsafe.Pointer(overlapped(off))))
	if ok != 0 {
		return true, nil
	}
	if errors.Is(err, errorLockViolation) || errors.Is(err, errorIOPending) {
		return false, nil
	}
	return false, os.NewSyscallError("LockFileEx", err)
}

func (l *locks) unlock(off int64) {
	procUnlockFileEx.Call(l.file(off).Fd(), 0, 1, 0, uintptr(unsafe.Pointer(overlapped(off))))
}

// lockedByOther tells whether somebody else has the byte locked. Windows can
// only find it out by trying. It is only asked with the table locked, and then
// nobody else tries to lock a slot.
func (l *locks) lockedByOther(off int64) (bool, error) {
	ok, err := l.tryLock(off)
	if ok {
		l.unlock(off)
	}
	return !ok, err
}

// markOpen takes a shared lock of openLock in the data file, and tells whether
// another handle has it too. Windows can only find that out by trying to lock it
// exclusively, which this handle must do before it has its own; gateLock keeps
// another one from doing the same in between, and from believing it is alone.
func (l *locks) markOpen() (bool, error) {
	if err := l.lock(gateLock); err != nil {
		return false, err
	}
	defer l.unlock(gateLock)
	alone, err := l.tryLock(openLock)
	if err != nil {
		return false, err
	}
	if alone {
		l.unlock(openLock)
	}
	ok, _, err := procLockFileEx.Call(l.data.Fd(), lockfileFailImmediately, 0, 1, 0,
		uintptr(unsafe.Pointer(overlapped(openLock))))
	if ok == 0 {
		return false, os.NewSyscallError("LockFileEx", err)
	}
	l.marked = true
	return !alone, nil
}

func (l *locks) unmarkOpen() {
	if l.marked {
		l.unlock(openLock)
		l.marked = false
	}
}
