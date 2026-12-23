package table

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/jncss/goisam/internal/pager"
)

// Check checks the whole file: the structure of each tree, that each record can
// be read and has the key it should, that each index has exactly one entry per
// record, and that the references exist. If visit is not nil, it is called once
// per page in use.
func (tx *Tx) Check(visit func(pager.PageID)) error {
	if _, err := tx.cat.Check(visit); err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	names, err := tx.Tables()
	if err != nil {
		return err
	}
	for _, name := range names {
		t, err := tx.Table(name)
		if err == nil {
			err = t.check(visit)
		}
		if err != nil {
			return fmt.Errorf("table %q: %w", name, err)
		}
	}
	return nil
}

func (t *Table) check(visit func(pager.PageID)) error {
	st, err := t.primary.Check(visit)
	if err != nil {
		return err
	}
	for _, ix := range t.indexes {
		ist, err := ix.tree.Check(visit)
		if err != nil {
			return fmt.Errorf("index %q: %w", ix.name, err)
		}
		if ist.Entries != st.Entries {
			return fmt.Errorf("%w: index %q has %d entries for %d records", ErrCorrupt, ix.name, ist.Entries, st.Entries)
		}
	}
	for _, r := range t.refs {
		if err := t.tx.checkTarget(&t.meta, t.meta.Fields[t.live[r.pos]]); errors.Is(err, ErrSchema) {
			return fmt.Errorf("%w: %w", ErrCorrupt, err)
		} else if err != nil {
			return err // it could not be read, which is another matter
		}
	}
	c := t.primary.Cursor()
	for ok := c.First(); ok; ok = c.Next() {
		rec, err := c.Value()
		if err != nil {
			return err
		}
		row, err := t.decode(rec)
		if err != nil {
			return err
		}
		pk, err := t.pk.encode(row)
		if err != nil {
			return err
		}
		if !bytes.Equal(pk, c.Key()) {
			return fmt.Errorf("%w: a record does not match its primary key", ErrCorrupt)
		}
		if t.serialPos >= 0 && row[t.serialPos].(int64) > t.serial {
			return fmt.Errorf("%w: a Serial value is greater than the counter (%d)", ErrCorrupt, t.serial)
		}
		for _, r := range t.refs {
			if err := t.checkRef(r, row, pk); errors.Is(err, ErrNoRef) {
				return fmt.Errorf("%w: %w", ErrCorrupt, err)
			} else if err != nil {
				return err
			}
		}
		for _, ix := range t.indexes {
			entry, n, err := t.entry(ix, row, pk)
			if err != nil {
				return err
			}
			if _, ok, err := ix.tree.Get(entry); err != nil {
				return err
			} else if !ok {
				return fmt.Errorf("%w: a record is missing from index %q", ErrCorrupt, ix.name)
			}
			if err := t.checkUnique(ix, row, entry, n); err != nil {
				return err
			}
		}
	}
	return c.Err()
}
