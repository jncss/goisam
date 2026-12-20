package table

import (
	"fmt"

	"github.com/jncss/goisam/internal/btree"
	"github.com/jncss/goisam/internal/pager"
)

// copyBatch is roughly how many bytes Copy copies in each transaction. The new
// pages are in memory until the commit: with a single one, the whole database
// would have to fit there.
var copyBatch = 16 << 20

// Copy copies all the tables of src, which must be a read transaction, to dst,
// which must be empty and have the same page size. As it inserts the keys in
// order, the pages end up full and dst has no free space, except for the little
// that each commit leaves.
//
// It makes several commits, and the catalog is saved in the last one: if it
// fails halfway, dst looks empty and must be thrown away.
func Copy(src *Tx, dst *pager.Pager) error {
	if src.w != nil {
		return fmt.Errorf("%w: the source must be a read transaction", ErrSchema)
	}
	w, err := dst.BeginWrite()
	if err != nil {
		return err
	}
	c := &copier{p: dst, w: w}
	defer func() { c.w.Rollback() }() // after the Commit it does nothing

	var metas []tableMeta
	cur := src.cat.Cursor()
	for ok := cur.First(); ok; ok = cur.Next() {
		b, err := cur.Value()
		if err != nil {
			return err
		}
		m, err := unmarshalMeta(b)
		if err != nil {
			return err
		}
		// The records are copied as they are: they keep their schema version, and the
		// definition keeps the fields there have been.
		if m.Root, err = c.tree(src.tree(m.Root)); err != nil {
			return fmt.Errorf("table %q: %w", m.Name, err)
		}
		for i := range m.Indexes {
			ix := &m.Indexes[i]
			if ix.Root, err = c.tree(src.tree(ix.Root)); err != nil {
				return fmt.Errorf("table %q: index %q: %w", m.Name, ix.Name, err)
			}
		}
		metas = append(metas, m)
	}
	if err := cur.Err(); err != nil {
		return err
	}

	cat := btree.Edit(c.w, 0)
	for _, m := range metas {
		b, err := m.marshal()
		if err == nil {
			err = cat.Put([]byte(m.Name), b)
		}
		if err != nil {
			return err
		}
	}
	if err := c.w.SetRoot(cat.Root()); err != nil {
		return err
	}
	return c.w.Commit()
}

type copier struct {
	p *pager.Pager
	w *pager.WriteTx
	n int // bytes copied to w
}

// tree copies a whole tree and returns the root of the copy.
func (c *copier) tree(src *btree.Tree) (pager.PageID, error) {
	dst := btree.Edit(c.w, 0)
	cur := src.Cursor()
	for ok := cur.First(); ok; ok = cur.Next() {
		val, err := cur.Value()
		if err != nil {
			return 0, err
		}
		if err := dst.Put(cur.Key(), val); err != nil {
			return 0, err
		}
		if c.n += len(cur.Key()) + len(val); c.n < copyBatch {
			continue
		}
		if err := c.w.Commit(); err != nil {
			return 0, err
		}
		w, err := c.p.BeginWrite()
		if err != nil {
			return 0, err
		}
		c.w, c.n = w, 0
		dst = btree.Edit(w, dst.Root())
	}
	return dst.Root(), cur.Err()
}
