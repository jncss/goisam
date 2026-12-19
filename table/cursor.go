package table

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/jncss/goisam/btree"
	"github.com/jncss/goisam/keyenc"
)

// Prefix és el començament d'un text. Serveix per cercar amb un Cursor:
//
//	for ok := c.Seek(Prefix("An")); ok && c.Matches(Prefix("An")); ok = c.Next()
type Prefix string

// Cursor recorre una taula en l'ordre de la clau primària o d'un índex. Els
// mètodes de cerca accepten només els primers camps de la clau, i llavors
// tracten totes les entrades que hi coincideixen com una de sola. Per exemple,
// per recórrer un índex (ciutat, nom):
//
//	for ok := c.Seek("Girona"); ok && c.Matches("Girona"); ok = c.Next() {
//		row, err := c.Row()
//		...
//	}
//	if err := c.Err(); err != nil { ... }
//
// En un camp String, l'últim valor pot ser un Prefix: llavors hi coincideixen tots
// els textos que comencen així.
//
// "Abans" i "després" es refereixen sempre a l'ordre de la clau, que en un camp
// Desc és de més gran a més petit.
//
// Es pot modificar la taula mentre es recorre. Però si es canvien els camps de
// l'índex que es recorre, un registre pot tornar a aparèixer més endavant.
type Cursor struct {
	t    *Table
	ix   *index // nil = clau primària
	tree *btree.Tree
	spec keyenc.Spec
	c    *btree.Cursor
	err  error
}

// Cursor crea un cursor, sense posicionar, sobre un índex ("" = clau primària).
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

// Valid indica si el cursor és sobre un registre.
func (c *Cursor) Valid() bool { return c.c.Valid() }

// Err retorna l'error de l'última operació. Arribar al final no és un error.
func (c *Cursor) Err() error {
	if c.err != nil {
		return c.err
	}
	return c.c.Err()
}

// reset deixa el cursor sense posició.
func (c *Cursor) reset(err error) bool {
	c.c, c.err = c.tree.Cursor(), err
	return false
}

// encode codifica els valors d'una cerca.
func (c *Cursor) encode(vals []any) ([]byte, error) {
	if n := len(vals); n > 0 {
		if p, ok := vals[n-1].(Prefix); ok {
			vals = append(vals[:n-1:n-1], string(p)) // el slice és del cridant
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

// First va al primer registre.
func (c *Cursor) First() bool { return c.seek(nil, func([]byte) bool { return c.c.First() }) }

// Last va a l'últim registre.
func (c *Cursor) Last() bool { return c.seek(nil, func([]byte) bool { return c.c.Last() }) }

// Seek va al primer registre que coincideix amb vals o hi va després.
func (c *Cursor) Seek(vals ...any) bool { return c.seek(vals, c.c.Seek) }

// SeekGT va al primer registre després de tots els que coincideixen amb vals.
func (c *Cursor) SeekGT(vals ...any) bool {
	return c.seek(vals, func(prefix []byte) bool {
		if end := keyenc.PrefixEnd(prefix); end != nil {
			return c.c.Seek(end)
		}
		return c.reset(nil)
	})
}

// SeekLT va a l'últim registre abans de tots els que coincideixen amb vals.
func (c *Cursor) SeekLT(vals ...any) bool { return c.seek(vals, c.c.SeekLT) }

// SeekLE va a l'últim registre que coincideix amb vals o hi va abans.
func (c *Cursor) SeekLE(vals ...any) bool {
	return c.seek(vals, func(prefix []byte) bool {
		if end := keyenc.PrefixEnd(prefix); end != nil {
			return c.c.SeekLT(end)
		}
		return c.c.Last()
	})
}

// Next avança al registre següent.
func (c *Cursor) Next() bool { return c.err == nil && c.c.Next() }

// Prev recula al registre anterior.
func (c *Cursor) Prev() bool { return c.err == nil && c.c.Prev() }

// Matches indica si els primers camps de la clau actual són exactament vals.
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

// Compare compara els primers camps de la clau actual amb vals, en l'ordre de
// l'índex: negatiu si la clau va abans, 0 si hi coincideix i positiu si va
// després.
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

// Key retorna els valors de la clau actual sense llegir el registre. En un
// índex són els camps indexats seguits de la clau primària.
func (c *Cursor) Key() ([]any, error) {
	if !c.Valid() {
		return nil, ErrNotFound
	}
	return c.spec.Decode(c.c.Key())
}

// Row llegeix el registre actual. Retorna ErrNotFound si el cursor no és vàlid
// o si el registre s'ha esborrat després de posicionar-lo.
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
		var ok bool
		if rec, ok, err = c.t.primary.Get(c.c.Key()[n:]); err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%w: l'índex %q apunta a un registre que no existeix", ErrCorrupt, c.ix.name)
		}
	}
	return c.t.decode(rec)
}
