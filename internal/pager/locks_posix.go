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

// dataOpen is a data file marked as open by this process (markOpen).
type dataOpen struct {
	rf    *readersFile // that of the first Pager
	users int
}

// readersFiles are those of this process. The mutex also protects their
// fields, and opened.
var readersFiles = struct {
	sync.Mutex
	byID   map[fileID]*readersFile
	opened map[fileID]*dataOpen
}{byID: map[fileID]*readersFile{}, opened: map[fileID]*dataOpen{}}

type locks struct {
	f      *os.File
	rf     *readersFile
	data   *os.File
	dataID fileID
	marked bool // it counts in opened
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

// markOpen takes a shared lock of openLock in the data file, and tells whether
// another Pager has the file open: one of this process with another readers
// file, or another process (F_GETLK only sees those). It is a read lock, because
// the data file can be open only for reading. The process has it only once, and
// loses it if it closes any descriptor of the data file, as when another Pager
// of the same file closes: then the others are no longer warned.
func (l *locks) markOpen() (bool, error) {
	rfs := &readersFiles
	rfs.Lock()
	defer rfs.Unlock()
	fi, err := l.data.Stat()
	if err != nil {
		return false, err
	}
	id, ok := idOf(fi)
	if !ok {
		return false, ErrNoShared
	}
	d := rfs.opened[id]
	if d == nil {
		if _, err := fcntlOf(l.data, syscall.F_SETLK, syscall.F_RDLCK, openLock); err != nil {
			return false, err
		}
		d = &dataOpen{rf: l.rf}
		rfs.opened[id] = d
	}
	d.users++
	l.dataID, l.marked = id, true
	if d.rf != l.rf {
		return true, nil
	}
	lk, err := fcntlOf(l.data, syscall.F_GETLK, syscall.F_WRLCK, openLock)
	return lk.Type != syscall.F_UNLCK, err
}

func (l *locks) unmarkOpen() {
	rfs := &readersFiles
	rfs.Lock()
	defer rfs.Unlock()
	if !l.marked {
		return
	}
	l.marked = false
	if d := rfs.opened[l.dataID]; d != nil {
		if d.users--; d.users == 0 {
			fcntlOf(l.data, syscall.F_SETLK, syscall.F_UNLCK, openLock)
			delete(rfs.opened, l.dataID)
		}
	}
}
