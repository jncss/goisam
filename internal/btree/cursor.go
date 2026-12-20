package btree

import "github.com/jncss/goisam/internal/pager"

// Cursor walks a tree in key order. Typical use:
//
//	c := t.Cursor()
//	for ok := c.Seek(start); ok; ok = c.Next() {
//		v, err := c.Value()
//		... c.Key(), v ...
//	}
//	if err := c.Err(); err != nil { ... }
//
// The tree can be modified during the walk (even deleting the current entry):
// Next and Prev go on from the last key visited.
type Cursor struct {
	t    *Tree
	path []step // empty = no position
	key  []byte
	mods uint64
	err  error
}

// Cursor creates a cursor without a position.
func (t *Tree) Cursor() *Cursor { return &Cursor{t: t} }

// Valid tells whether the cursor is on an entry.
func (c *Cursor) Valid() bool { return len(c.path) > 0 }

// Err returns the error of the last operation. Reaching the end is not an
// error.
func (c *Cursor) Err() error { return c.err }

// Key returns the current key, or nil if the cursor is not valid. It must not
// be modified, and in an Edit tree it is only valid until the cursor moves.
func (c *Cursor) Key() []byte { return c.key }

// Value reads the current value (nil if the cursor is not valid). Large values
// are read from the overflow pages on each call; if it is not called, they cost
// nothing. If the tree has changed it returns the new value, or ErrDeleted if
// the entry is gone. It must not be modified, and in an Edit tree it is only
// valid until the next modification.
func (c *Cursor) Value() (val []byte, err error) {
	if !c.Valid() {
		return nil, nil
	}
	if c.mods != c.t.mods {
		v, ok, err := c.t.Get(c.key)
		if err == nil && !ok {
			err = ErrDeleted
		}
		return v, err
	}
	defer catch(&err)
	leaf := c.path[len(c.path)-1]
	return c.t.value(leaf.n, leaf.idx)
}

// First goes to the first entry.
func (c *Cursor) First() bool {
	return c.move(func() error { return c.descend(c.t.root, +1) })
}

// Last goes to the last entry.
func (c *Cursor) Last() bool {
	return c.move(func() error { return c.descend(c.t.root, -1) })
}

// Seek goes to the first entry with a key >= key.
func (c *Cursor) Seek(key []byte) bool {
	return c.move(func() error {
		_, err := c.seekGE(key)
		return err
	})
}

// SeekLT goes to the last entry with a key < key. It is the starting point to
// walk a range [start, key) backwards.
func (c *Cursor) SeekLT(key []byte) bool {
	return c.move(func() error { return c.seekLT(key) })
}

// Next moves to the next entry. If the cursor is not valid, it returns false.
func (c *Cursor) Next() bool {
	if !c.Valid() {
		return false
	}
	return c.move(func() error {
		if c.mods != c.t.mods {
			// If the key is gone, seekGE has already gone to the next one.
			if exact, err := c.seekGE(c.key); err != nil || !exact {
				return err
			}
		}
		return c.advance(+1)
	})
}

// Prev moves to the previous entry. If the cursor is not valid, it returns
// false.
func (c *Cursor) Prev() bool {
	if !c.Valid() {
		return false
	}
	return c.move(func() error {
		if c.mods != c.t.mods {
			return c.seekLT(c.key)
		}
		return c.advance(-1)
	})
}

// move runs a movement and leaves the cursor in a consistent state.
func (c *Cursor) move(f func() error) bool {
	c.err = c.t.err
	if c.err == nil {
		c.err = c.try(f)
	}
	if c.err != nil {
		c.path = c.path[:0]
	}
	if len(c.path) == 0 {
		c.key = nil
		return false
	}
	c.mods = c.t.mods
	return true
}

func (c *Cursor) try(f func() error) (err error) {
	defer catch(&err)
	if err := f(); err != nil || len(c.path) == 0 {
		return err
	}
	leaf := c.path[len(c.path)-1]
	k := leaf.n.key(leaf.idx)
	if c.t.w != nil {
		// The page can change in place: a copy is needed to know where we were.
		k = append(c.key[:0], k...)
	}
	c.key = k
	return nil
}

func (c *Cursor) seekGE(key []byte) (exact bool, err error) {
	if c.t.root == 0 {
		c.path = c.path[:0]
		return false, nil
	}
	path, exact, err := c.t.find(c.path, key)
	if err != nil {
		return false, err
	}
	c.path = path
	leaf := &path[len(path)-1]
	if leaf.idx == leaf.n.count() {
		leaf.idx--
		return false, c.advance(+1)
	}
	return exact, nil
}

func (c *Cursor) seekLT(key []byte) error {
	if c.t.root == 0 {
		c.path = c.path[:0]
		return nil
	}
	path, _, err := c.t.find(c.path, key)
	if err != nil {
		return err
	}
	c.path = path
	return c.advance(-1)
}

// advance moves the cursor one entry in direction dir (+1 or -1). If there are
// no more, the path is left empty.
func (c *Cursor) advance(dir int) error {
	for l := len(c.path) - 1; l >= 0; l-- {
		s := &c.path[l]
		i := s.idx + dir
		if i < 0 || i >= s.n.count() {
			continue
		}
		s.idx = i
		c.path = c.path[:l+1]
		if s.n.isLeaf() {
			return nil
		}
		return c.push(s.n.child(i), dir)
	}
	c.path = c.path[:0]
	return nil
}

// descend places the cursor on the first (+1) or the last (-1) entry.
func (c *Cursor) descend(root pager.PageID, dir int) error {
	c.path = c.path[:0]
	if root == 0 {
		return nil
	}
	return c.push(root, dir)
}

// push goes down from id to a leaf along the corresponding edge.
func (c *Cursor) push(id pager.PageID, dir int) error {
	for len(c.path) < maxDepth {
		n, err := c.t.load(id)
		if err != nil {
			return err
		}
		i := 0
		if dir < 0 {
			i = n.count() - 1
		}
		c.path = append(c.path, step{id, n, i})
		if n.isLeaf() {
			return nil
		}
		id = n.child(i)
	}
	return errTooDeep()
}
