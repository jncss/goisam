//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package pager

import "os"

// This platform has no shared mode: as sharedSupported fails, the rest is never
// called.
func sharedSupported() error { return ErrNoShared }

type locks struct{ f *os.File }

func openLocks(path string, mode os.FileMode, data *os.File) (*locks, error) { return nil, ErrNoShared }

func (l *locks) close()                                {}
func (l *locks) lock(off int64) error                  { return ErrNoShared }
func (l *locks) tryLock(off int64) (bool, error)       { return false, ErrNoShared }
func (l *locks) unlock(off int64)                      {}
func (l *locks) lockedByOther(off int64) (bool, error) { return false, ErrNoShared }
func (l *locks) markOpen() (bool, error)               { return false, ErrNoShared }
func (l *locks) unmarkOpen()                           {}
