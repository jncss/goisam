package pager

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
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
//   - The write turn is a lock on the data file. With the turn, if the meta is from
//     another process, the free list is loaded again.
//   - Readers register in the file path + ReadersSuffix. Each open Pager has a slot
//     there with the txid of its oldest reader, and keeps it locked while it lives: a
//     slot without a lock belongs to a dead process and does not count.
//
// The locks belong to the operating system, which releases them when the
// process dies.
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
	f     *os.File
	slot  int64  // position of our slot
	value uint64 // what is written there
}

func openShared(path string, mode os.FileMode) (*shared, error) {
	if err := sharedSupported(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+ReadersSuffix, os.O_RDWR|os.O_CREATE, mode)
	if err != nil {
		return nil, err
	}
	s := &shared{f: f}
	if err := s.takeSlot(); err != nil {
		f.Close()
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
		ok, err := tryLockRange(s.f, s.slot)
		if err != nil {
			return err
		}
		if ok {
			// The slot may belong to a dead process.
			s.value = 1
			return s.set(0)
		}
	}
}

// close releases the slot: closing the file removes its lock.
func (s *shared) close() { s.f.Close() }

func (s *shared) lockTable() error { return lockRange(s.f, 0) }
func (s *shared) unlockTable()     { unlockRange(s.f, 0) }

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
		alive, err := rangeLocked(s.f, off)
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
func (p *Pager) enterWriter() (oldest uint64, err error) {
	if p.shared == nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.minReader(), nil
	}
	if err := lockWrite(p.f, p.busy); err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			unlockWrite(p.f)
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
func lockWrite(f *os.File, busy time.Duration) error {
	var deadline time.Time
	if busy > 0 {
		deadline = time.Now().Add(busy)
	}
	if err := pollRange(f, queueLock, deadline); err != nil {
		return err
	}
	defer unlockRange(f, queueLock)
	return pollRange(f, writeLock, deadline)
}

func unlockWrite(f *os.File) { unlockRange(f, writeLock) }

// Positions of the locks in the data file, where the data will never reach.
const (
	queueLock = 1<<62 + iota
	writeLock
)

// pollRange tries to lock until deadline. The operating system can wait, but
// not with a time limit.
func pollRange(f *os.File, off int64, deadline time.Time) error {
	for wait := 20 * time.Microsecond; ; wait = min(2*wait, time.Millisecond) {
		ok, err := tryLockRange(f, off)
		if ok || err != nil {
			return err
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			return ErrBusy
		}
		time.Sleep(wait)
	}
}

// ErrNoShared means that this platform does not support Options.Shared yet.
var ErrNoShared = fmt.Errorf("pager: shared mode: %w", errors.ErrUnsupported)
