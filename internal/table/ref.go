package table

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"github.com/jncss/goisam/internal/keyenc"
)

// ref is a field with Field.Ref: its value must be the primary key of a record
// of table to, or NULL.
type ref struct {
	name    string
	pos     int // within a record
	to      string
	cascade bool
}

// leads tells whether some key begins with this field. Ref fields need it:
// otherwise, deleting a record of the other table would mean looking through
// this whole one. Text does not do, because it mixes different values.
func (m *tableMeta) leads(field int) bool {
	return m.Key[0].Field == field ||
		slices.ContainsFunc(m.Indexes, func(ix indexMeta) bool { return ix.Parts[0].Field == field && !ix.Parts[0].Text })
}

// checkTarget checks that the table of Ref exists and has a key like the field.
func (tx *Tx) checkTarget(m *tableMeta, f fieldMeta) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%w: field %q of %q refers to table %q, which %s", ErrSchema, f.Name, m.Name, f.Ref, fmt.Sprintf(format, args...))
	}
	target := m
	if f.Ref != m.Name {
		t, err := tx.Table(f.Ref)
		if errors.Is(err, ErrNoTable) {
			return fail("does not exist: it must be created first")
		}
		if err != nil {
			return err
		}
		target = &t.meta
	}
	if len(target.Key) != 1 {
		return fail("has a primary key of more than one field")
	}
	if k := target.Fields[target.Key[0].Field]; k.Kind != f.Kind {
		return fail("has a primary key of type %v, and the field is %v", k.Kind, f.Kind)
	}
	return nil
}

// checkRef checks that the record that row[r.pos] refers to exists. pk is the
// key of row: a record can refer to itself.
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
	if ok, err := target.exists(key); ok || err != nil {
		return err
	}
	return t.conflict(ErrNoRef, r, v)
}

// exists tells whether there is a record with this primary key, without reading
// it.
func (t *Table) exists(pk []byte) (bool, error) {
	c := t.primary.Cursor()
	ok := c.Seek(pk) && bytes.Equal(c.Key(), pk)
	return ok, c.Err()
}

// recordID identifies a record within a transaction.
type recordID struct {
	t  *Table
	pk string
}

// load reads a record that must be there.
func (id recordID) load() ([]any, error) {
	rec, ok, err := id.t.primary.Get([]byte(id.pk))
	if err == nil && !ok {
		err = id.missing()
	}
	if err != nil {
		return nil, err
	}
	return id.t.decode(rec)
}

func (id recordID) missing() error {
	return fmt.Errorf("%w: an index of %q has a record that does not exist", ErrCorrupt, id.t.meta.Name)
}

// closure returns the records of t with these primary keys and all those that
// must be deleted with them because they refer to them with Cascade. It
// modifies nothing. If some record that must not be deleted refers to them, it
// returns ErrInUse.
//
// There can be millions: only their keys are kept.
func (t *Table) closure(pks [][]any) ([]recordID, error) {
	var list []recordID
	seen := map[recordID]bool{}
	for _, vals := range pks {
		pk, err := t.encodePK(vals)
		if err != nil {
			return nil, err
		}
		id := recordID{t, string(pk)}
		if seen[id] {
			continue // repeated
		}
		ok, err := t.exists(pk)
		if err == nil && !ok {
			err = ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		seen[id] = true
		list = append(list, id)
	}

	// Those that refer to them without Cascade, but might still have to be deleted
	// by some other path.
	type blocker struct {
		id  recordID
		err error
	}
	var blockers []blocker

	for i := 0; i < len(list); i++ {
		t := list[i].t
		from, err := t.tx.referers(t.meta.Name)
		if err != nil {
			return nil, err
		}
		if len(from) == 0 {
			continue
		}
		row, err := list[i].load()
		if err != nil {
			return nil, err
		}
		key := row[t.pk.pos[0]]
		for _, o := range from {
			for _, r := range o.refs {
				if r.to != t.meta.Name {
					continue
				}
				err := o.eachReferer(r, key, func(pk []byte) error {
					id := recordID{o, string(pk)}
					if seen[id] {
						return nil
					}
					if !r.cascade {
						err := o.conflict(ErrInUse, r, key)
						if !slices.ContainsFunc(o.refs, func(r ref) bool { return r.cascade }) {
							return err // it will not be deleted by any other path
						}
						blockers = append(blockers, blocker{id, err})
						return nil
					}
					seen[id] = true
					list = append(list, id)
					return nil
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

// eachReferer calls f with the primary key of each record of t that has v in
// the field of r.
func (t *Table) eachReferer(r ref, v any, f func(pk []byte) error) error {
	tree, spec := t.primary, t.pk.spec
	var cols keyenc.Spec // the fields before the primary key
	if t.pk.pos[0] != r.pos {
		// validate has checked that there is one (leads).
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

// referers returns the tables that have some field that refers to name.
func (tx *Tx) referers(name string) ([]*Table, error) {
	if tx.refs == nil {
		refs := map[string][]string{}
		c := tx.cat.Cursor()
		for ok := c.First(); ok; ok = c.Next() {
			b, err := c.Value()
			if err != nil {
				return nil, err
			}
			// So as not to open all the tables. Within a name, the quotes would be \" and
			// would not match.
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

// AddRef makes a field have to hold the primary key of a record of table
// target, like Field.Ref and Field.Cascade. If some record does not comply, it
// returns ErrNoRef and the table stays the same.
func (t *Table) AddRef(field, target string, cascade bool) error {
	if err := t.writable(); err != nil {
		return err
	}
	m := t.meta.clone()
	i := m.field(field)
	if i < 0 {
		return fmt.Errorf("%w: there is no field %q", ErrSchema, field)
	}
	if old := m.Fields[i].Ref; old != "" {
		return fmt.Errorf("%w: field %q already refers to %q", ErrSchema, field, old)
	}
	if target == "" {
		return fmt.Errorf("%w: field %q must say which table it refers to", ErrSchema, field)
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

// DropRef removes the reference of a field. The values do not change.
func (t *Table) DropRef(field string) error {
	if err := t.writable(); err != nil {
		return err
	}
	m := t.meta.clone()
	i := m.field(field)
	if i < 0 || m.Fields[i].Ref == "" {
		return fmt.Errorf("%w: there is no field %q with a reference", ErrSchema, field)
	}
	m.Fields[i].Ref, m.Fields[i].Cascade = "", false
	return t.alter(m)
}

// referred tells whether some record of t has a value (not NULL) in the field
// of r. It reads at most two entries: the NULLs are all together.
func (t *Table) referred(r ref) (bool, error) {
	tree, spec := t.primary, t.pk.spec
	if t.pk.pos[0] != r.pos {
		ix := t.indexes[slices.IndexFunc(t.indexes, func(ix *index) bool { return ix.cols.pos[0] == r.pos && !ix.cols.spec[0].Text })]
		tree, spec = ix.tree, ix.cols.spec
	}
	c := tree.Cursor()
	if !c.First() {
		return false, c.Err()
	}
	if !spec[0].Nullable {
		return true, nil
	}
	null, err := spec[:1].Encode(nil, nil)
	if err != nil {
		return false, err
	}
	if !bytes.HasPrefix(c.Key(), null) {
		return true, nil
	}
	end := keyenc.PrefixEnd(null)
	if end == nil {
		return false, nil // all the keys begin with null
	}
	if c.Seek(end) {
		return true, nil
	}
	return false, c.Err()
}

// Clear deletes all the records of the table at once, without reading them, and
// keeps the definition, the indexes and the numbering of the Serial field. If a
// record of another table refers to one of them, it returns ErrInUse, also with
// Cascade: those have to be deleted first.
func (t *Table) Clear() error {
	if err := t.writable(); err != nil {
		return err
	}
	from, err := t.tx.referers(t.meta.Name)
	if err != nil {
		return err
	}
	for _, o := range from {
		if o == t {
			continue // they go away together
		}
		for _, r := range o.refs {
			if r.to != t.meta.Name {
				continue
			}
			used, err := o.referred(r)
			if err != nil {
				return err
			}
			if used {
				return o.conflict(ErrInUse, r, nil)
			}
		}
	}
	if err := t.primary.Drop(); err != nil {
		return t.tx.fail(err)
	}
	for _, ix := range t.indexes {
		if err := ix.tree.Drop(); err != nil {
			return t.tx.fail(err)
		}
	}
	return nil
}
