//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package pager

import (
	"errors"
	"os"
	"syscall"
)

// lockFile takes a flock to keep two processes (or two Opens of the same
// process) from opening the same file at once, unless all of them use Shared.
func lockFile(f *os.File, shared bool) error {
	how := syscall.LOCK_EX
	if shared {
		how = syscall.LOCK_SH
	}
	for {
		err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK):
			return ErrLocked
		}
		return err
	}
}

func unlockFile(f *os.File) { syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }

// flockAlone tells whether nobody else has a flock of the file, which has a
// shared one, and leaves it shared. Changing a flock lets go of it first, even
// when the new one cannot be had: for a moment, another one that tries the same
// can believe it is alone too, and one that opens it without Shared can get in
// (then this one gets ErrLocked).
func flockAlone(f *os.File) (bool, error) {
	var err error
	for {
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil && !errors.Is(err, syscall.EWOULDBLOCK) {
		return false, err
	}
	return err == nil, lockFile(f, true)
}
