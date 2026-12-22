//go:build linux && !goisam_posix

package pager

import (
	"errors"
	"os"
	"syscall"
)

// The locks are OFD (open file description) ones: they belong to each Open and
// not to each process. With the POSIX ones, two Opens of the same process would
// not see each other, and closing one would lose the locks of the other. They
// are not in package syscall.
const (
	fOFDGetlk  = 36
	fOFDSetlk  = 37
	fOFDSetlkw = 38
)

func sharedSupported() error { return nil }

// locks locks bytes of the readers file and, those of the write turn, of the
// data file.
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

// fcntl operates on the lock of a single byte.
func (l *locks) fcntl(cmd int, typ int16, off int64) (syscall.Flock_t, error) {
	for {
		lk := syscall.Flock_t{Type: typ, Start: off, Len: 1} // Whence 0 = SEEK_SET
		if err := syscall.FcntlFlock(l.file(off).Fd(), cmd, &lk); err != syscall.EINTR {
			return lk, err
		}
	}
}

// lock waits until it has the byte.
func (l *locks) lock(off int64) error {
	_, err := l.fcntl(fOFDSetlkw, syscall.F_WRLCK, off)
	return err
}

func (l *locks) tryLock(off int64) (bool, error) {
	_, err := l.fcntl(fOFDSetlk, syscall.F_WRLCK, off)
	if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES) {
		return false, nil
	}
	return err == nil, err
}

func (l *locks) unlock(off int64) { l.fcntl(fOFDSetlk, syscall.F_UNLCK, off) }

// lockedByOther tells whether somebody else has the byte locked.
func (l *locks) lockedByOther(off int64) (bool, error) {
	lk, err := l.fcntl(fOFDGetlk, syscall.F_WRLCK, off)
	return lk.Type != syscall.F_UNLCK, err
}

// markOpen takes a shared lock of openLock in the data file, and tells whether
// another Open has it too. It is a read lock, because the data file can be open
// only for reading, and F_OFD_GETLK does not see those of this same Open.
func (l *locks) markOpen() (bool, error) {
	if _, err := l.fcntl(fOFDSetlk, syscall.F_RDLCK, openLock); err != nil {
		return false, err
	}
	l.marked = true
	lk, err := l.fcntl(fOFDGetlk, syscall.F_WRLCK, openLock)
	return lk.Type != syscall.F_UNLCK, err
}

func (l *locks) unmarkOpen() {
	if l.marked {
		l.unlock(openLock)
		l.marked = false
	}
}
