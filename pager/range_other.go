//go:build !linux

package pager

import "os"

// This platform has no shared mode yet: as sharedSupported fails, the rest is
// never called.
func sharedSupported() error { return ErrNoShared }

func lockRange(f *os.File, off int64) error            { return ErrNoShared }
func tryLockRange(f *os.File, off int64) (bool, error) { return false, ErrNoShared }
func unlockRange(f *os.File, off int64)                {}
func rangeLocked(f *os.File, off int64) (bool, error)  { return false, ErrNoShared }
