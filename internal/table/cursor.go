package table

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/jncss/goisam/internal/btree"
	"github.com/jncss/goisam/internal/keyenc"
)

// Prefix is the beginning of a string. It is used to search with a Cursor:
//
//	for ok := c.Seek(Prefix("An")); ok && c.Matches(Prefix("An")); ok = c.Next()
type Prefix string

// Cursor walks a table in the order of the primary key or of an index. The
// search methods accept only the first fields of the key, and then they treat
// all the entries that match them as a single one. For example, to walk an
// index (city, name):
//
//	for ok := c.Seek("Girona"); ok && c.Matches("Girona"); ok = c.Next() {
//		row, err := c.Row()
//		...
//	}
//	if err := c.Err(); err != nil { ... }
//
// In a String field, the last value can be a Prefix: then all the strings that
// begin that way match it.
//
// "Before" and "after" always refer to the order of the key, which in a Desc
// field goes from largest to smallest.
//
// The table can be modified while it is being walked. But if the fields of the
// index being walked are changed, a record can show up again later on.
type Cursor struct {
	t    *Table
	ix   *index // nil = primary key
	tree *btree.Tree
	spec keyenc.Spec
	c    *btree.Cursor
	recs *btree.Cursor // in an index, to look up the records; nil until needed
	err  error
}

// Cursor creates a cursor, without a position, on an index ("" = primary key).
func (t *Table) Cursor(index string) (*Cursor, error) {
	if err := t.usable(); err != nil {
		return nil, err
	}
	c := &Cursor{t: t, tree: t.primary, spec: t.pk.spec}
	if index != "" {
		i := t.index(index)
		if i < 0 {
			return nil, fmt.Errorf("%w: %q", ErrNoIndex, index)
		}
		c.ix = t.indexes[i]
		c.tree, c.spec = c.ix.tree, c.ix.full
	}
	c.c = c.tree.Cursor()
	return c, nil
}

// Valid tells whether the cursor is on a record.
func (c *Cursor) Valid() bool { return c.c.Valid() }

// Err returns the error of the last operation. Reaching the end is not an
// error.
func (c *Cursor) Err() error {
	if c.err != nil {
		return c.err
	}
	return c.c.Err()
}

// reset leaves the cursor without a position.
func (c *Cursor) reset(err error) bool {
	c.c, c.err = c.tree.Cursor(), err
	return false
}

// encode encodes the values of a search.
func (c *Cursor) encode(vals []any) ([]byte, error) {
	if n := len(vals); n > 0 {
		if p, ok := vals[n-1].(Prefix); ok {
			vals = append(vals[:n-1:n-1], string(p)) // the slice belongs to the caller
			return c.spec.EncodePrefix(nil, vals...)
		}
	}
	return c.spec.EncodeSearch(nil, vals...)
}

func (c *Cursor) seek(vals []any, f func(prefix []byte) bool) bool {
	if err := c.t.usable(); err != nil {
		return c.reset(err)
	}
	prefix, err := c.encode(vals)
	if err != nil {
		return c.reset(err)
	}
	c.err = nil
	return f(prefix)
}

// First goes to the first record.
func (c *Cursor) First() bool { return c.seek(nil, func([]byte) bool { return c.c.First() }) }

// Last goes to the last record.
func (c *Cursor) Last() bool { return c.seek(nil, func([]byte) bool { return c.c.Last() }) }

// Seek goes to the first record that matches vals or comes after it.
func (c *Cursor) Seek(vals ...any) bool { return c.seek(vals, c.c.Seek) }

// SeekGT goes to the first record after all those that match vals.
func (c *Cursor) SeekGT(vals ...any) bool {
	return c.seek(vals, func(prefix []byte) bool {
		if end := keyenc.PrefixEnd(prefix); end != nil {
			return c.c.Seek(end)
		}
		return c.reset(nil)
	})
}

// SeekLT goes to the last record before all those that match vals.
func (c *Cursor) SeekLT(vals ...any) bool { return c.seek(vals, c.c.SeekLT) }

// SeekLE goes to the last record that matches vals or comes before it.
func (c *Cursor) SeekLE(vals ...any) bool {
	return c.seek(vals, func(prefix []byte) bool {
		if end := keyenc.PrefixEnd(prefix); end != nil {
			return c.c.SeekLT(end)
		}
		return c.c.Last()
	})
}

// Next moves to the next record.
func (c *Cursor) Next() bool { return c.err == nil && c.c.Next() }

// Prev moves to the previous record.
func (c *Cursor) Prev() bool { return c.err == nil && c.c.Prev() }

// Matches tells whether the first fields of the current key are exactly vals.
func (c *Cursor) Matches(vals ...any) bool {
	if !c.Valid() {
		return false
	}
	prefix, err := c.encode(vals)
	if err != nil {
		return c.reset(err)
	}
	return bytes.HasPrefix(c.c.Key(), prefix)
}

// Compare compares the first fields of the current key with vals, in the order
// of the index: negative if the key comes before, 0 if it matches and positive
// if it comes after.
func (c *Cursor) Compare(vals ...any) (int, error) {
	if !c.Valid() {
		return 0, ErrNotFound
	}
	prefix, err := c.encode(vals)
	if err != nil || bytes.HasPrefix(c.c.Key(), prefix) {
		return 0, err
	}
	return bytes.Compare(c.c.Key(), prefix), nil
}

// Key returns the values of the current key without reading the record. In an
// index they are the indexed fields followed by the primary key.
func (c *Cursor) Key() ([]any, error) {
	if !c.Valid() {
		return nil, ErrNotFound
	}
	return c.spec.Decode(c.c.Key())
}

// Row reads the current record. It returns ErrNotFound if the cursor is not
// valid or if the record has been deleted since the cursor was placed on it.
func (c *Cursor) Row() ([]any, error) {
	if !c.Valid() {
		return nil, ErrNotFound
	}
	rec, err := c.c.Value()
	if errors.Is(err, btree.ErrDeleted) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if c.ix != nil {
		n, err := c.ix.cols.spec.PrefixLen(c.c.Key())
		if err != nil {
			return nil, err
		}
		// A cursor remembers the pages of the previous search: usually they share all
		// but the last one.
		if c.recs == nil {
			c.recs = c.t.primary.Cursor()
		}
		pk := c.c.Key()[n:]
		ok := c.recs.Seek(pk) && bytes.Equal(c.recs.Key(), pk)
		if err := c.recs.Err(); err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%w: index %q points to a record that does not exist", ErrCorrupt, c.ix.name)
		}
		if rec, err = c.recs.Value(); err != nil {
			return nil, err
		}
	}
	return c.t.decode(rec)
}
