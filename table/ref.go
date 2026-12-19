package table

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"github.com/jncss/goisam/keyenc"
)

// ref és un camp amb Field.Ref: el seu valor ha de ser la clau primària d'un
// registre de la taula to, o NULL.
type ref struct {
	name    string
	pos     int // dins d'un registre
	to      string
	cascade bool
}

// leads diu si alguna clau comença per aquest camp. Els de Ref ho necessiten: si
// no, per esborrar un registre de l'altra taula caldria mirar tota aquesta. Text no
// serveix, perquè hi ha valors diferents que s'hi barregen.
func (m *tableMeta) leads(field int) bool {
	return m.Key[0].Field == field ||
		slices.ContainsFunc(m.Indexes, func(ix indexMeta) bool { return ix.Parts[0].Field == field && !ix.Parts[0].Text })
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
	return t.conflict(ErrNoRef, r, v)
}

// doomed és un registre que s'ha d'esborrar.
type doomed struct {
	t       *Table
	pk      []byte
	row     []any    // nil quan ja s'ha mirat qui hi fa referència
	entries [][]byte // les seves entrades a cada índex
}

// recordID identifica un registre dins d'una transacció.
type recordID struct {
	t  *Table
	pk string
}

// closure retorna els registres de t amb aquestes claus primàries i tots els que
// s'han d'esborrar amb ells perquè hi fan referència amb Cascade. No modifica res.
// Si hi fa referència algun registre que no s'ha d'esborrar, retorna ErrInUse.
func (t *Table) closure(pks [][]any) ([]doomed, error) {
	var list []doomed
	seen := map[recordID]bool{}
	add := func(t *Table, pk, rec []byte) error {
		row, err := t.decode(rec)
		if err != nil {
			return err
		}
		d := doomed{t, pk, row, make([][]byte, len(t.indexes))}
		for i, ix := range t.indexes {
			if d.entries[i], _, err = t.entry(ix, row, pk); err != nil {
				return err
			}
		}
		list = append(list, d)
		seen[recordID{t, string(pk)}] = true
		return nil
	}
	for _, vals := range pks {
		pk, err := t.encodePK(vals)
		if err != nil {
			return nil, err
		}
		if seen[recordID{t, string(pk)}] {
			continue // repetit
		}
		rec, ok, err := t.primary.Get(pk)
		if err == nil && !ok {
			err = ErrNotFound
		}
		if err == nil {
			err = add(t, pk, rec)
		}
		if err != nil {
			return nil, err
		}
	}

	// Els que hi fan referència sense Cascade, però que encara es podrien haver
	// d'esborrar per un altre camí.
	type blocker struct {
		id  recordID
		err error
	}
	var blockers []blocker

	for i := 0; i < len(list); i++ {
		t, row := list[i].t, list[i].row
		list[i].row = nil
		from, err := t.tx.referers(t.meta.Name)
		if err != nil {
			return nil, err
		}
		for _, o := range from {
			for _, r := range o.refs {
				if r.to != t.meta.Name {
					continue
				}
				err := o.eachReferer(r, row[t.pk.pos[0]], func(pk []byte) error {
					id := recordID{o, string(pk)}
					if seen[id] {
						return nil
					}
					if !r.cascade {
						err := o.conflict(ErrInUse, r, row[t.pk.pos[0]])
						if !slices.ContainsFunc(o.refs, func(r ref) bool { return r.cascade }) {
							return err // no s'esborrarà per cap altre camí
						}
						blockers = append(blockers, blocker{id, err})
						return nil
					}
					pk = bytes.Clone(pk)
					rec, ok, err := o.primary.Get(pk)
					if err == nil && !ok {
						err = fmt.Errorf("%w: un índex de %q té un registre que no existeix", ErrCorrupt, o.meta.Name)
					}
					if err != nil {
						return err
					}
					return add(o, pk, rec)
				})
				if err != nil {
					return nil, err
				}
			}
		}
	}
	for _, b := range blockers {
		if !seen[b.id] {
			return nil, b.err
		}
	}
	return list, nil
}

// eachReferer crida f amb la clau primària de cada registre de t que té v al camp
// de r.
func (t *Table) eachReferer(r ref, v any, f func(pk []byte) error) error {
	tree, spec := t.primary, t.pk.spec
	var cols keyenc.Spec // els camps que hi ha abans de la clau primària
	if t.pk.pos[0] != r.pos {
		// validate ha comprovat que n'hi ha un (leads).
		ix := t.indexes[slices.IndexFunc(t.indexes, func(ix *index) bool { return ix.cols.pos[0] == r.pos && !ix.cols.spec[0].Text })]
		tree, spec, cols = ix.tree, ix.cols.spec, ix.cols.spec
	}
	prefix, err := spec[:1].Encode(nil, v)
	if err != nil {
		return err
	}
	c := tree.Cursor()
	for ok := c.Seek(prefix); ok && bytes.HasPrefix(c.Key(), prefix); ok = c.Next() {
		n, err := cols.PrefixLen(c.Key())
		if err != nil {
			return err
		}
		if err := f(c.Key()[n:]); err != nil {
			return err
		}
	}
	return c.Err()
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
// target, com Field.Ref i Field.Cascade. Si algun registre no ho compleix, retorna
// ErrNoRef i la taula queda igual.
func (t *Table) AddRef(field, target string, cascade bool) error {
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
	m.Fields[i].Ref, m.Fields[i].Cascade = target, cascade
	if err := m.validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrSchema, err)
	}
	if err := t.tx.checkTarget(&m, m.Fields[i]); err != nil {
		return err
	}
	r := ref{field, slices.Index(t.live, i), target, cascade}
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
	m.Fields[i].Ref, m.Fields[i].Cascade = "", false
	return t.alter(m)
}
