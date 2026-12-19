package table

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/jncss/goisam/pager"
)

// Check comprova tot el fitxer: l'estructura de cada arbre, que cada registre
// es pugui llegir i tingui la clau que li toca, i que cada índex tingui
// exactament una entrada per registre, i que les referències existeixin. Si visit no és nil, la crida un cop per
// pàgina en ús.
func (tx *Tx) Check(visit func(pager.PageID)) error {
	if _, err := tx.cat.Check(visit); err != nil {
		return fmt.Errorf("catàleg: %w", err)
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
			return fmt.Errorf("taula %q: %w", name, err)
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
			return fmt.Errorf("índex %q: %w", ix.name, err)
		}
		if ist.Entries != st.Entries {
			return fmt.Errorf("%w: l'índex %q té %d entrades per a %d registres", ErrCorrupt, ix.name, ist.Entries, st.Entries)
		}
	}
	for _, r := range t.refs {
		if err := t.tx.checkTarget(&t.meta, t.meta.Fields[t.live[r.pos]]); err != nil {
			return fmt.Errorf("%w: %w", ErrCorrupt, err)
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
			return fmt.Errorf("%w: un registre no correspon a la seva clau primària", ErrCorrupt)
		}
		if t.serialPos >= 0 && row[t.serialPos].(int64) > t.serial {
			return fmt.Errorf("%w: un valor Serial és més gran que el comptador (%d)", ErrCorrupt, t.serial)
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
				return fmt.Errorf("%w: falta un registre a l'índex %q", ErrCorrupt, ix.name)
			}
			if err := t.checkUnique(ix, row, entry, n); err != nil {
				return err
			}
		}
	}
	return c.Err()
}
