//go:build darwin || freebsd || netbsd || openbsd || dragonfly || (linux && goisam_posix)

package pager

import (
	"context"
	"errors"
	"os"
	"sync"
	"syscall"
	"time"
)

// POSIX locks belong to the process, and closing any of its descriptors of a
// file loses all of them. That is why each process opens the readers file only
// once (readersFile), keeps track itself of which Pager has each lock, and also
// puts there those of the write turn.

func sharedSupported() error { return nil }

// fileID identifies a file, whatever the path used to open it.
type fileID struct{ dev, ino uint64 }

// readersFile is a readers file open in this process.
type readersFile struct {
	f     *os.File
	extra []*os.File // other descriptors, which cannot be closed before f
	id    fileID
	users int
	held  map[int64]*locks // who in this process has each byte
}

// readersFiles are those of this process. The mutex also protects their
// fields.
var readersFiles = struct {
	sync.Mutex
	byID map[fileID]*readersFile
}{byID: map[fileID]*readersFile{}}

type locks struct {
	f    *os.File
	rf   *readersFile
	data *os.File
}

func idOf(fi os.FileInfo) (fileID, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{uint64(st.Dev), uint64(st.Ino)}, true
}

func openLocks(path string, mode os.FileMode, data *os.File) (*locks, error) {
	rfs := &readersFiles
	rfs.Lock()
	defer rfs.Unlock()
	use := func(rf *readersFile) (*locks, error) {
		rf.users++
		return &locks{f: rf.f, rf: rf, data: data}, nil
	}
	if fi, err := os.Stat(path); err == nil {
		if id, ok := idOf(fi); ok && rfs.byID[id] != nil {
			return use(rfs.byID[id])
		}
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, mode)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close() // it is not in byID: nobody has locks on it
		return nil, err
	}
	id, ok := idOf(fi)
	if !ok {
		f.Close()
		return nil, ErrNoShared
	}
	if rf := rfs.byID[id]; rf != nil {
		// The path has changed under it, but it is a file of this process: closing f
		// would lose its locks.
		rf.extra = append(rf.extra, f)
		return use(rf)
	}
	rf := &readersFile{f: f, id: id, held: map[int64]*locks{}}
	rfs.byID[id] = rf
	return use(rf)
}

// close releases the locks of this Pager, and closes the file if it was the
// last one.
func (l *locks) close() {
	rfs := &readersFiles
	rfs.Lock()
	defer rfs.Unlock()
	rf := l.rf
	for off, who := range rf.held {
		if who == l {
			l.fcntl(syscall.F_SETLK, syscall.F_UNLCK, off)
			delete(rf.held, off)
		}
	}
	if rf.users--; rf.users == 0 {
		for _, f := range rf.extra {
			f.Close()
		}
		rf.f.Close()
		delete(rfs.byID, rf.id)
	}
}

// fcntl operates on the lock of a single byte of the readers file.
func (l *locks) fcntl(cmd int, typ int16, off int64) (syscall.Flock_t, error) {
	return fcntlOf(l.f, cmd, typ, off)
}

func fcntlOf(f *os.File, cmd int, typ int16, off int64) (syscall.Flock_t, error) {
	for {
		lk := syscall.Flock_t{Type: typ, Start: off, Len: 1} // Whence 0 = SEEK_SET
		if err := syscall.FcntlFlock(f.Fd(), cmd, &lk); err != syscall.EINTR {
			return lk, err
		}
	}
}

// lock waits until it has the byte. F_SETLKW cannot be used: the system would
// let another Pager of this process through.
func (l *locks) lock(off int64) error { return l.poll(context.Background(), off, time.Time{}) }

func (l *locks) tryLock(off int64) (bool, error) {
	rfs := &readersFiles
	rfs.Lock()
	defer rfs.Unlock()
	if who := l.rf.held[off]; who != nil {
		return who == l, nil
	}
	_, err := l.fcntl(syscall.F_SETLK, syscall.F_WRLCK, off)
	if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	l.rf.held[off] = l
	return true, nil
}

func (l *locks) unlock(off int64) {
	rfs := &readersFiles
	rfs.Lock()
	defer rfs.Unlock()
	if l.rf.held[off] == l {
		l.fcntl(syscall.F_SETLK, syscall.F_UNLCK, off)
		delete(l.rf.held, off)
	}
}

// lockedByOther tells whether somebody else has the byte locked. F_GETLK only
// sees those of other processes.
func (l *locks) lockedByOther(off int64) (bool, error) {
	rfs := &readersFiles
	rfs.Lock()
	defer rfs.Unlock()
	if who := l.rf.held[off]; who != nil {
		return who != l, nil
	}
	lk, err := l.fcntl(syscall.F_GETLK, syscall.F_WRLCK, off)
	return lk.Type != syscall.F_UNLCK, err
}

// markOpen tells whether another Pager has the data file open. Here there
// can be no locks of the data file but its flock: on macOS and BSD it and those
// of fcntl are the same, and F_GETLK would see the flock of every Pager, even
// this one. So it tries to make its flock exclusive, and makes it shared again.
func (l *locks) markOpen() (bool, error) {
	alone, err := flockAlone(l.data)
	return !alone, err
}

// unmarkOpen has nothing to do: the flock stays until the Pager closes.
func (l *locks) unmarkOpen() {}
