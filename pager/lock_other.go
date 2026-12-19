//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package pager

import "os"

// En aquesta plataforma encara no hi ha bloqueig de fitxer: l'aplicació ha
// de garantir que només un procés obre el fitxer.
func lockFile(f *os.File, shared bool) error { return nil }
func unlockFile(f *os.File)                  {}
