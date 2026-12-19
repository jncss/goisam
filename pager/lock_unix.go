//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package pager

import (
	"errors"
	"os"
	"syscall"
)

// lockFile agafa un flock per evitar que dos processos (o dos Open del mateix
// procés) obrin alhora el mateix fitxer, tret que tots ho facin amb Shared.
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
