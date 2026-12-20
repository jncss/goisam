//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package pager

import "os"

// This platform has no file locking yet: the application must make sure that
// only one process opens the file.
func lockFile(f *os.File, shared bool) error { return nil }
func unlockFile(f *os.File)                  {}
