package table

import (
	"fmt"

	"github.com/jncss/goisam/btree"
	"github.com/jncss/goisam/pager"
)

// copyBatch és quants bytes copia Copy, aproximadament, a cada transacció. Les
// pàgines noves són en memòria fins al commit: en una de sola, hi hauria de
// cabre tota la base de dades.
var copyBatch = 16 << 20

// Copy copia totes les taules de src, que ha de ser de lectura, a dst, que ha de
// ser buit i amb la mateixa mida de pàgina. Com que insereix les claus en ordre,
// les pàgines queden plenes i dst no té espai lliure, tret del poc que deixa
// cada commit.
//
// Fa diversos commits, i el catàleg es desa a l'últim: si falla a mitges, dst
// sembla buit i s'ha de llençar.
func Copy(src *Tx, dst *pager.Pager) error {
	if src.w != nil {
		return fmt.Errorf("%w: l'origen ha de ser una transacció de lectura", ErrSchema)
	}
	w, err := dst.BeginWrite()
	if err != nil {
		return err
	}
	c := &copier{p: dst, w: w}
	defer func() { c.w.Rollback() }() // després del Commit no fa res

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
		// Es copien els registres tal com són: conserven la versió d'esquema, i
		// la definició els camps que hi ha hagut.
		if m.Root, err = c.tree(src.tree(m.Root)); err != nil {
			return fmt.Errorf("taula %q: %w", m.Name, err)
		}
		for i := range m.Indexes {
			ix := &m.Indexes[i]
			if ix.Root, err = c.tree(src.tree(ix.Root)); err != nil {
				return fmt.Errorf("taula %q: índex %q: %w", m.Name, ix.Name, err)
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
	n int // bytes copiats a w
}

// tree copia un arbre sencer i retorna l'arrel de la còpia.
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
