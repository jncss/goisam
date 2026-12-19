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

// fcntlRange operates on the lock of a single byte.
func fcntlRange(f *os.File, cmd int, typ int16, off int64) (syscall.Flock_t, error) {
	for {
		lk := syscall.Flock_t{Type: typ, Start: off, Len: 1} // Whence 0 = SEEK_SET
		if err := syscall.FcntlFlock(f.Fd(), cmd, &lk); err != syscall.EINTR {
			return lk, err
		}
	}
}

func lockRange(f *os.File, off int64) error {
	_, err := fcntlRange(f, fOFDSetlkw, syscall.F_WRLCK, off)
	return err
}

func tryLockRange(f *os.File, off int64) (bool, error) {
	_, err := fcntlRange(f, fOFDSetlk, syscall.F_WRLCK, off)
	if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES) {
		return false, nil
	}
	return err == nil, err
}

func unlockRange(f *os.File, off int64) { fcntlRange(f, fOFDSetlk, syscall.F_UNLCK, off) }

// rangeLocked tells whether somebody else has the byte locked.
func rangeLocked(f *os.File, off int64) (bool, error) {
	lk, err := fcntlRange(f, fOFDGetlk, syscall.F_WRLCK, off)
	return lk.Type != syscall.F_UNLCK, err
}
