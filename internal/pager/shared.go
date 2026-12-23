package pager

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// # Shared mode
//
// With Options.Shared, several processes on the same machine can have the file
// open. The rules are the same as within a process: one writer at a time, and
// snapshot readers that block nobody. What changes is that the state that is
// only in memory in exclusive mode has to be shared:
//
//   - The current meta is read again at the start of each transaction (refresh). If
//     it has changed, the cache is emptied, because a reused page has the same ID and
//     different content. This is never needed in the middle of a transaction: the
//     pages seen by a live reader do not change.
//   - The write turn is a lock. With the turn, if the meta is from another process,
//     the free list is loaded again.
//   - Readers register in the file path + ReadersSuffix. Each open Pager has a slot
//     there with the txid of its oldest reader, and keeps it locked while it lives: a
//     slot without a lock belongs to a dead process and does not count.
//
// The locks belong to the operating system, which releases them when the
// process dies. Each one belongs to an Open, not to a process: another Pager of
// the same process sees it as another process would. Each system does it its
// own way (locks_*.go):
//
//   - Linux: OFD locks (fcntl), which belong to each Open.
//   - Windows: LockFileEx, which belongs to each handle. As whoever has a range
//     locked is the only one who can read it, all the locks are moved lockShift
//     bytes forward, beyond any data.
//   - macOS and BSD: POSIX locks (fcntl), which belong to the process, and closing
//     any descriptor of the file loses all of them. That is why each process opens
//     the readers file only once, keeps track itself of which Pager has each
//     lock, and also puts there the locks of the write turn, so as never to have
//     them in the data file, which is opened and closed elsewhere. With the tag
//     goisam_posix, Linux uses them too, to test them.
//
// All of this only works if every process that has the file open uses the same
// readers file. The path of the data file is resolved first, so that a symbolic
// link leads to the same one. And each Pager marks the data file itself as open
// (markOpen): whoever opens it and finds it open by others, but nobody alive in
// its readers file, is using another one (the file was renamed, or its readers
// file deleted, while in use) and gets ErrLocked. A hard link is not detected.
//
// A new reader reads the meta and registers, and a writer looks at who is
// registered, both while holding the lock of the table. So either the writer
// sees the reader, or the reader comes later and reads the current meta, of
// which the writer reuses nothing.
//
// Readers file (little-endian):
//
//	0   magic      [8]byte   the lock of this byte is the lock of the table
//	8*i slot i     u64       txid of the oldest reader + 1, or 0 if there is none
//
// It is never deleted automatically, because another process could be opening
// it. It can be deleted if no process has the data file open.

// ReadersSuffix is added to the name of the data file to get that of the
// readers file.
const ReadersSuffix = "-readers"

// metaRetries is how many times the meta is read again if both are unreadable,
// which can happen if another process is writing them right then.
const metaRetries = 20

var readersMagic = [8]byte{'G', 'O', 'I', 'S', 'A', 'M', 'R', 1}

type shared struct {
	f     *os.File // the readers file
	l     *locks
	slot  int64  // position of our slot
	value uint64 // what is written there
}

func openShared(path string, mode os.FileMode, data *os.File) (*shared, error) {
	if err := sharedSupported(); err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	l, err := openLocks(path+ReadersSuffix, mode, data)
	if err != nil {
		return nil, err
	}
	s := &shared{f: l.f, l: l}
	if err := s.takeSlot(); err != nil {
		l.close()
		return nil, err
	}
	return s, nil
}

func (s *shared) takeSlot() error {
	if err := s.lockTable(); err != nil {
		return err
	}
	defer s.unlockTable()
	var b [8]byte
	if n, _ := s.f.ReadAt(b[:], 0); n == 0 {
		if _, err := s.f.WriteAt(readersMagic[:], 0); err != nil {
			return err
		}
	} else if b != readersMagic {
		return fmt.Errorf("%w: %s is not a readers file", ErrCorrupt, s.f.Name())
	}
	for s.slot = 8; ; s.slot += 8 {
		ok, err := s.l.tryLock(s.slot)
		if err != nil {
			return err
		}
		if ok {
			break
		}
	}
	err := s.checkOthers()
	if err == nil {
		// The slot may belong to a dead process.
		s.value = 1
		err = s.set(0)
	}
	if err != nil {
		s.l.unmarkOpen()
		s.l.unlock(s.slot)
	}
	return err
}

// checkOthers marks the data file as open and fails if somebody else has it
// open but is not in this readers file. The table must be locked, so that the
// others of this readers file have their slot already.
func (s *shared) checkOthers() error {
	others, err := s.l.markOpen()
	if err != nil || !others {
		return err
	}
	st, err := s.f.Stat()
	if err != nil {
		return err
	}
	for off := int64(8); off+8 <= st.Size(); off += 8 {
		if off == s.slot {
			continue
		}
		if alive, err := s.l.lockedByOther(off); alive || err != nil {
			return err
		}
	}
	return fmt.Errorf("%w: another process has it open with another readers file than %s (was the file renamed, or its readers file deleted, while in use?)", ErrLocked, s.f.Name())
}

// close releases the slot. Closing the file would be enough, but Windows does
// not say when it releases the locks then.
func (s *shared) close() {
	s.l.unlock(s.slot)
	s.l.unmarkOpen()
	s.l.close()
}

// die leaves the slot as when the process dies: only the operating system
// releases the locks.
func (s *shared) die() { s.l.close() }

func (s *shared) lockTable() error { return s.l.lock(0) }
func (s *shared) unlockTable()     { s.l.unlock(0) }

// set writes the slot. The table must be locked.
func (s *shared) set(v uint64) error {
	if v == s.value {
		return nil
	}
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	if _, err := s.f.WriteAt(b[:], s.slot); err != nil {
		return err
	}
	s.value = v
	return nil
}

// minReader is the oldest reader of the other live processes. The table must be
// locked.
func (s *shared) minReader() (uint64, error) {
	lowest := unknownTxID
	st, err := s.f.Stat()
	if err != nil {
		return 0, err
	}
	b := make([]byte, st.Size())
	if _, err := s.f.ReadAt(b, 0); err != nil {
		return 0, err
	}
	for off := int64(8); off+8 <= int64(len(b)); off += 8 {
		v := binary.LittleEndian.Uint64(b[off:])
		if v == 0 || off == s.slot || v-1 >= lowest {
			continue
		}
		alive, err := s.l.lockedByOther(off)
		if err != nil {
			return 0, err
		}
		if alive {
			lowest = v - 1
		}
	}
	return lowest, nil
}

// refresh brings the meta up to date if another process has committed. p.mu
// must be held.
func (p *Pager) refresh() error {
	if p.shared == nil || p.writing {
		return nil
	}
	m, err := p.readMeta()
	for i := 0; err != nil && i < metaRetries; i++ {
		time.Sleep(time.Millisecond)
		m, err = p.readMeta()
	}
	if err != nil {
		return err
	}
	if m.TxID > p.meta.TxID {
		p.cache.clear()
		p.meta, p.counts = m, m.counts
	}
	return nil
}

func (p *Pager) readMeta() (Meta, error) {
	m0, err0 := readMetaAt(p.d, 0)
	m1, err1 := readMetaAt(p.d, int64(p.pageSize))
	if err0 != nil || (err1 == nil && m1.TxID > m0.TxID) {
		m0, err0 = m1, err1
	}
	if err0 != nil {
		return m0, fmt.Errorf("%w: no valid meta page: %v", ErrCorrupt, err0)
	}
	if int(m0.PageSize) != p.pageSize {
		return m0, fmt.Errorf("%w: the page size has changed", ErrCorrupt)
	}
	return m0, nil
}

// enterReader brings the meta that a new reader will see up to date and, if
// needed, registers it. p.mu must be held.
func (p *Pager) enterReader() error {
	if p.shared == nil {
		return nil
	}
	if len(p.readers) > 0 {
		// The slot already has an older txid, which protects this one too.
		return p.refresh()
	}
	if err := p.shared.lockTable(); err != nil {
		return err
	}
	defer p.shared.unlockTable()
	if err := p.refresh(); err != nil {
		return err
	}
	return p.shared.set(p.meta.TxID + 1)
}

// leaveReader updates the slot when a snapshot has no readers left. If it
// fails, the slot is left with a txid that is too old, which is not dangerous.
// p.mu must be held.
func (p *Pager) leaveReader() error {
	if p.shared == nil || p.closed {
		return nil
	}
	v := p.minReader() + 1 // 0 if there are none left
	if v == p.shared.value {
		return nil
	}
	if err := p.shared.lockTable(); err != nil {
		return err
	}
	defer p.shared.unlockTable()
	return p.shared.set(v)
}

// enterWriter is called while holding the write turn of this process. It takes
// that of all the processes, brings the state up to date and returns the oldest
// reader.
func (p *Pager) enterWriter(ctx context.Context) (oldest uint64, err error) {
	if p.shared == nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		// One that begins from now on sees at least this. It matters with group commit:
		// if it begins right now, and a flush ends before release looks, release hands
		// over pages that it still sees.
		m, _ := p.visible()
		return min(p.minReader(), m.TxID), nil
	}
	if err := p.shared.lockWrite(ctx, p.busy); err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			p.shared.unlockWrite()
		}
	}()
	p.mu.Lock()
	defer p.mu.Unlock()
	if oldest, err = p.scanReaders(); err != nil {
		return 0, err
	}
	if p.flTxID != p.meta.TxID {
		if err := p.loadFreelist(); err != nil {
			return 0, err
		}
	}
	// A failed commit of another process may have grown the file too.
	st, err := p.f.Stat()
	if err != nil {
		return 0, err
	}
	p.fileSize = st.Size()
	p.writing = true
	return oldest, nil
}

func (p *Pager) scanReaders() (uint64, error) {
	if err := p.shared.lockTable(); err != nil {
		return 0, err
	}
	defer p.shared.unlockTable()
	if err := p.refresh(); err != nil {
		return 0, err
	}
	others, err := p.shared.minReader()
	return min(others, p.minReader()), err
}

// lockWrite waits for the write turn between processes, for at most busy (<=0 =
// no limit). Whoever waits holds the queue lock: a process that never stops
// writing has to go through it, so it never leaves the others without a turn.
func (s *shared) lockWrite(ctx context.Context, busy time.Duration) error {
	var deadline time.Time
	if busy > 0 {
		deadline = time.Now().Add(busy)
	}
	if err := s.l.poll(ctx, queueLock, deadline); err != nil {
		return err
	}
	defer s.l.unlock(queueLock)
	return s.l.poll(ctx, writeLock, deadline)
}

func (s *shared) unlockWrite() { s.l.unlock(writeLock) }

// Positions of the locks of the write turn, where the data will never reach.
// On Linux and Windows they are in the data file, and elsewhere in the readers
// one.
const (
	queueLock = 1<<62 + iota
	writeLock
	openLock // of the data file, everywhere: a shared one while it is open (markOpen)
	gateLock // only on Windows, while markOpen looks at openLock
)

// poll tries to lock until deadline (zero = no limit) or until ctx ends. The
// operating system can wait, but not with a time limit.
func (l *locks) poll(ctx context.Context, off int64, deadline time.Time) error {
	for wait := 20 * time.Microsecond; ; wait = min(2*wait, time.Millisecond) {
		ok, err := l.tryLock(off)
		if ok || err != nil {
			return err
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			return ErrBusy
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		time.Sleep(wait)
	}
}

// isTurnLock tells whether a lock is one of those of the write turn.
func isTurnLock(off int64) bool { return off >= queueLock }

// ErrNoShared means that this platform does not support Options.Shared.
var ErrNoShared = fmt.Errorf("goisam: shared mode: %w", errors.ErrUnsupported)
