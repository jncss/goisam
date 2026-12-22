package pager

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
)

// Salvage reads a damaged file, only for goisam recover. Unlike a Pager, it
// needs neither the free list nor the whole length of the file, and it also
// gives the state before the last commit, if its meta page is still there. It
// never writes.
type Salvage struct {
	f       *os.File
	mode    os.FileMode
	states  []*Snapshot
	damaged map[PageID]bool
}

// Snapshot is the state after a commit. It implements btree.Reader. In the one
// before the last commit, a page may have been reused by a writer that died:
// what is read there has to be checked.
type Snapshot struct {
	s *Salvage
	m Meta
}

// OpenSalvage opens a file for reading what can be read. Nobody else can have it
// open. It fails if there is no valid meta page.
func OpenSalvage(path string) (*Salvage, error) {
	f, err := openFile(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f, false); err != nil {
		f.Close()
		return nil, err
	}
	s := &Salvage{f: f, damaged: map[PageID]bool{}}
	last, err := loadMeta(f, true) // the old format too: what is saved is made new
	if err == nil {
		var st os.FileInfo
		if st, err = f.Stat(); err == nil {
			s.mode = st.Mode().Perm()
		}
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	s.states = []*Snapshot{{s, last}}
	for id, off := range []int64{0, int64(last.PageSize)} {
		m, err := readMetaAt(f, off)
		if IsOld(err) {
			err = nil
		}
		if err != nil || m.PageSize != last.PageSize {
			s.damaged[PageID(id)] = true
		} else if m.TxID < last.TxID {
			s.states = append(s.states, &Snapshot{s, m})
		}
	}
	return s, nil
}

// Close closes the file.
func (s *Salvage) Close() error {
	unlockFile(s.f)
	return s.f.Close()
}

// Mode returns the permissions of the file.
func (s *Salvage) Mode() os.FileMode { return s.mode }

// States returns the states that there are, the last one first. There is always
// at least one.
func (s *Salvage) States() []*Snapshot { return s.states }

// Damaged returns the pages that were needed and could not be read.
func (s *Salvage) Damaged() []PageID { return slices.Sorted(maps.Keys(s.damaged)) }

// Root returns the root of the layer above.
func (n *Snapshot) Root() PageID { return n.m.Root }

// PageSize returns the size of the pages.
func (n *Snapshot) PageSize() int { return int(n.m.PageSize) }

// Read returns a page if it is intact. Any error, also one of the disk, means
// that this page is lost, and not that the others are.
func (n *Snapshot) Read(id PageID) ([]byte, error) {
	if id < MetaPages || id >= n.m.NumPages {
		return nil, fmt.Errorf("%w: %d", ErrInvalidPage, id)
	}
	buf := make([]byte, n.PageSize())
	_, err := n.s.f.ReadAt(buf, int64(id)*int64(len(buf)))
	if err == nil && !pageIntact(id, buf) {
		err = errors.New("wrong checksum")
	}
	if err != nil {
		n.s.damaged[id] = true
		return nil, fmt.Errorf("%w: page %d: %w", ErrCorrupt, id, err)
	}
	if n.m.format == oldVersion {
		return buf, nil
	}
	if w := pageTxID(buf); w == 0 || w > n.m.TxID {
		// In the state before the last commit, it is a page that a later one has
		// reused: it is not damaged, but it is not of this state.
		if n == n.s.states[0] {
			n.s.damaged[id] = true
		}
		return nil, fmt.Errorf("%w: page %d was written by transaction %d, after %d", ErrCorrupt, id, w, n.m.TxID)
	}
	return buf[:len(buf)-PageTrailer], nil
}
