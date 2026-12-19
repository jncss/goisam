package table

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"github.com/jncss/goisam/btree"
	"github.com/jncss/goisam/keyenc"
)

// ref és un camp amb Field.Ref: el seu valor ha de ser la clau primària d'un
// registre de la taula to, o NULL.
type ref struct {
	name string
	pos  int // dins d'un registre
	to   string
}

// leads diu si alguna clau comença per aquest camp. Els de Ref ho necessiten: si
// no, per esborrar un registre de l'altra taula caldria mirar tota aquesta.
func (m *tableMeta) leads(field int) bool {
	return m.Key[0].Field == field ||
		slices.ContainsFunc(m.Indexes, func(ix indexMeta) bool { return ix.Parts[0].Field == field })
}

// checkTarget comprova que la taula de Ref existeixi i tingui una clau com el camp.
func (tx *Tx) checkTarget(m *tableMeta, f fieldMeta) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%w: el camp %q de %q fa referència a la taula %q, que %s", ErrSchema, f.Name, m.Name, f.Ref, fmt.Sprintf(format, args...))
	}
	target := m
	if f.Ref != m.Name {
		t, err := tx.Table(f.Ref)
		if errors.Is(err, ErrNoTable) {
			return fail("no existeix: cal crear-la abans")
		}
		if err != nil {
			return err
		}
		target = &t.meta
	}
	if len(target.Key) != 1 {
		return fail("té una clau primària de més d'un camp")
	}
	if k := target.Fields[target.Key[0].Field]; k.Kind != f.Kind {
		return fail("té la clau primària de tipus %v, i el camp és %v", k.Kind, f.Kind)
	}
	return nil
}

// checkRef comprova que el registre que diu row[r.pos] existeixi. pk és la clau de
// row: un registre pot fer referència a si mateix.
func (t *Table) checkRef(r ref, row []any, pk []byte) error {
	v := row[r.pos]
	if v == nil {
		return nil
	}
	target, err := t.tx.Table(r.to)
	if err != nil {
		return err
	}
	key, err := target.pk.spec.Encode(nil, v)
	if err != nil {
		return err
	}
	if target == t && bytes.Equal(key, pk) {
		return nil
	}
	c := target.primary.Cursor() // Get llegiria tot el registre
	if c.Seek(key) && bytes.Equal(c.Key(), key) {
		return nil
	}
	if err := c.Err(); err != nil {
		return err
	}
	return fmt.Errorf("%w: el camp %q de %q val %#v, i no és a %q", ErrNoRef, r.name, t.meta.Name, v, r.to)
}

// checkUnused comprova que cap registre, tret d'ell mateix, faci referència al
// registre row de clau pk.
func (t *Table) checkUnused(row []any, pk []byte) error {
	from, err := t.tx.referers(t.meta.Name)
	if err != nil {
		return err
	}
	for _, o := range from {
		for _, r := range o.refs {
			if r.to != t.meta.Name {
				continue
			}
			tree, spec, self := o.leading(r, t, row, pk)
			prefix, err := spec.Encode(nil, row[t.pk.pos[0]])
			if err != nil {
				return err
			}
			c := tree.Cursor()
			for ok := c.Seek(prefix); ok && bytes.HasPrefix(c.Key(), prefix); ok = c.Next() {
				if !bytes.Equal(c.Key(), self) {
					return fmt.Errorf("%w: el registre %#v de %q surt al camp %q de %q", ErrInUse, row[t.pk.pos[0]], t.meta.Name, r.name, o.meta.Name)
				}
			}
			if err := c.Err(); err != nil {
				return err
			}
		}
	}
	return nil
}

// leading retorna un arbre de t amb la clau que comença pel camp de r, i la
// codificació d'aquest camp. Si target és t, self és l'entrada del registre row.
func (t *Table) leading(r ref, target *Table, row []any, pk []byte) (tree *btree.Tree, spec keyenc.Spec, self []byte) {
	if t.pk.pos[0] == r.pos {
		if t == target {
			self = pk
		}
		return t.primary, t.pk.spec[:1], self
	}
	// validate ha comprovat que n'hi ha un.
	ix := t.indexes[slices.IndexFunc(t.indexes, func(ix *index) bool { return ix.cols.pos[0] == r.pos })]
	if t == target {
		// Un registre desat té totes les entrades: no pot fallar.
		self, _, _ = t.entry(ix, row, pk)
	}
	return ix.tree, ix.cols.spec[:1], self
}

// referers retorna les taules que tenen algun camp que fa referència a name.
func (tx *Tx) referers(name string) ([]*Table, error) {
	if tx.refs == nil {
		refs := map[string][]string{}
		c := tx.cat.Cursor()
		for ok := c.First(); ok; ok = c.Next() {
			b, err := c.Value()
			if err != nil {
				return nil, err
			}
			// Per no haver d'obrir totes les taules. Dins d'un nom, les cometes
			// serien \" i no hi coincidirien.
			if !bytes.Contains(b, []byte(`"Ref":`)) {
				continue
			}
			t, err := tx.Table(string(c.Key()))
			if err != nil {
				return nil, err
			}
			for _, r := range t.refs {
				if !slices.Contains(refs[r.to], t.meta.Name) {
					refs[r.to] = append(refs[r.to], t.meta.Name)
				}
			}
		}
		if err := c.Err(); err != nil {
			return nil, err
		}
		tx.refs = refs
	}
	var out []*Table
	for _, n := range tx.refs[name] {
		t, err := tx.Table(n)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// AddRef fa que un camp hagi de tenir la clau primària d'un registre de la taula
// target, com Field.Ref. Si algun registre ja no ho compleix, retorna ErrNoRef i
// la taula queda igual.
func (t *Table) AddRef(field, target string) error {
	if err := t.writable(); err != nil {
		return err
	}
	m := t.meta.clone()
	i := m.field(field)
	if i < 0 {
		return fmt.Errorf("%w: no hi ha cap camp %q", ErrSchema, field)
	}
	if old := m.Fields[i].Ref; old != "" {
		return fmt.Errorf("%w: el camp %q ja fa referència a %q", ErrSchema, field, old)
	}
	if target == "" {
		return fmt.Errorf("%w: el camp %q ha de dir a quina taula fa referència", ErrSchema, field)
	}
	m.Fields[i].Ref = target
	if err := m.validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrSchema, err)
	}
	if err := t.tx.checkTarget(&m, m.Fields[i]); err != nil {
		return err
	}
	r := ref{field, slices.Index(t.live, i), target}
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
		if err := t.checkRef(r, row, c.Key()); err != nil {
			return err
		}
	}
	if err := c.Err(); err != nil {
		return err
	}
	return t.alter(m)
}

// DropRef treu la referència d'un camp. Els valors no canvien.
func (t *Table) DropRef(field string) error {
	if err := t.writable(); err != nil {
		return err
	}
	m := t.meta.clone()
	i := m.field(field)
	if i < 0 || m.Fields[i].Ref == "" {
		return fmt.Errorf("%w: no hi ha cap camp %q amb referència", ErrSchema, field)
	}
	m.Fields[i].Ref = ""
	return t.alter(m)
}
