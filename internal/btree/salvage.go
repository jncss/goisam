package btree

import (
	"bytes"
	"errors"

	"github.com/jncss/goisam/internal/pager"
)

// Lost is a part of a tree that cannot be read: the entry Key or, if it is nil,
// all those there were in [Lo, Hi) (nil Hi = no limit).
type Lost struct {
	Key, Lo, Hi []byte
}

// Salvage walks the entries of a damaged tree with keys in [lo, hi) (nil hi = no
// limit), in order. What cannot be read is given to lost, in its place, and the
// walk goes on. It only stops if entry or lost return an error.
func Salvage(r Reader, root pager.PageID, lo, hi []byte, entry func(key, val []byte) error, lost func(Lost) error) error {
	if root == 0 {
		return nil
	}
	s := &salvager{t: View(r, root), lo: lo, hi: hi, entry: entry, lost: lost, seen: map[pager.PageID]bool{}}
	return s.walk(root, 1, nil, nil)
}

type salvager struct {
	t      *Tree
	lo, hi []byte
	entry  func(key, val []byte) error
	lost   func(Lost) error
	seen   map[pager.PageID]bool
}

// clip returns the part of [lo, hi) that is wanted, and whether there is any.
func (s *salvager) clip(lo, hi []byte) ([]byte, []byte, bool) {
	if bytes.Compare(lo, s.lo) < 0 {
		lo = s.lo
	}
	if hi == nil || s.hi != nil && bytes.Compare(hi, s.hi) > 0 {
		hi = s.hi
	}
	return lo, hi, hi == nil || bytes.Compare(lo, hi) < 0
}

func (s *salvager) walk(id pager.PageID, depth int, lo, hi []byte) error {
	clo, chi, ok := s.clip(lo, hi)
	if !ok {
		return nil
	}
	n, keys, err := s.load(id, depth, lo, hi)
	if err != nil {
		return s.lost(Lost{Lo: clo, Hi: chi})
	}
	for i, k := range keys {
		if n.isLeaf() {
			if bytes.Compare(k, clo) < 0 || chi != nil && bytes.Compare(k, chi) >= 0 {
				continue
			}
			val, err := s.value(n, i)
			if err != nil {
				err = s.lost(Lost{Key: k})
			} else {
				err = s.entry(k, val)
			}
			if err != nil {
				return err
			}
			continue
		}
		from, to := lo, hi
		if i > 0 {
			from = k
		}
		if i+1 < len(keys) {
			to = keys[i+1]
		}
		if err := s.walk(n.child(i), depth+1, from, to); err != nil {
			return err
		}
	}
	return nil
}

// load reads a page and checks all of it, so that nothing else can fail. The
// checksum says that it is as it was written, but not that it belongs here.
func (s *salvager) load(id pager.PageID, depth int, lo, hi []byte) (n node, keys [][]byte, err error) {
	defer catch(&err)
	if depth > maxDepth || s.seen[id] {
		return nil, nil, errTooDeep()
	}
	s.seen[id] = true
	if n, err = s.t.load(id); err != nil {
		return nil, nil, err
	}
	if err := checkLayout(n); err != nil {
		return nil, nil, err
	}
	for i := range n.count() {
		k := n.key(i)
		if i > 0 && bytes.Compare(keys[i-1], k) >= 0 ||
			(n.isLeaf() || i > 0) && bytes.Compare(k, lo) < 0 || hi != nil && bytes.Compare(k, hi) >= 0 {
			return nil, nil, errors.New("key out of place")
		}
		keys = append(keys, k)
	}
	return n, keys, nil
}

func (s *salvager) value(n node, i int) (val []byte, err error) {
	defer catch(&err)
	return s.t.value(n, i)
}
