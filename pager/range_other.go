//go:build !linux

package pager

import "os"

// En aquesta plataforma encara no hi ha mode compartit: com que
// sharedSupported falla, la resta no es crida mai.
func sharedSupported() error { return ErrNoShared }

func lockRange(f *os.File, off int64) error            { return ErrNoShared }
func tryLockRange(f *os.File, off int64) (bool, error) { return false, ErrNoShared }
func unlockRange(f *os.File, off int64)                {}
func rangeLocked(f *os.File, off int64) (bool, error)  { return false, ErrNoShared }
