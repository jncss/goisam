//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package pager

import (
	"errors"
	"os"
	"syscall"
)

// lockFile agafa un lock exclusiu (flock) per evitar que dos processos (o
// dos Open del mateix procés) escriguin alhora al mateix fitxer.
func lockFile(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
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
