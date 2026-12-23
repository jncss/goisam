package table

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"sync"

	"github.com/jncss/goisam/internal/btree"
	"github.com/jncss/goisam/internal/keyenc"
	"github.com/jncss/goisam/internal/record"
)

// Table is a table opened within a transaction. A record is a []any with one
// value per field, in the order of the definition; NULL is nil. The same types
// as in keyenc.Spec.Encode are accepted, and reading returns the canonical ones
// (int64, uint64, float64, string, []byte and bool).
type Table struct {
	tx      *Tx
	*schema // replaced, never modified: see schema
	primary *btree.Tree
	indexes []*index // in the order of schema.keys
	dropped bool
	serial  int64 // last value of the Serial field; meta.Serial is the saved one
}

// index is an index of a Table.
type index struct {
	*indexKey
	tree *btree.Tree
}

// schema is a definition and everything that is derived from it. Transactions
// of several goroutines share it (see Cache): once created it is not modified.
// The positions are within a record.
type schema struct {
	meta      tableMeta
	live      []int // position in meta.Fields of each live field
	columns   []string
	layout    *record.Layout
	current   *decoder // of the current version
	pk        keySpec
	keys      []indexKey // one per index
	serialPos int        // -1 if there is none
	refs      []ref

	// The decoders of the old versions are created when they are needed:
	// uint16 -> *decoder. It is a pointer so that a schema can be copied.
	decoders *sync.Map
}

type indexKey struct {
	name   string
	unique bool
	cols   keySpec
	full   keyenc.Spec // cols followed by the primary key
}

// keySpec is a key made of fields of a record.
type keySpec struct {
	spec keyenc.Spec
	pos  []int
}

func (k keySpec) encode(row []any) ([]byte, error) {
	vals := make([]any, len(k.pos))
	for i, p := range k.pos {
		vals[i] = row[p]
	}
	return k.spec.Encode(nil, vals...)
}

func (k keySpec) hasNull(row []any) bool {
	return slices.ContainsFunc(k.pos, func(p int) bool { return row[p] == nil })
}

// decoder converts records of an old version to the current schema.
type decoder struct {
	layout *record.Layout
	src    []int // for each current field, its position in the layout; -1 = defs
	defs   []any
}

// setSchema adopts a definition. t.indexes must already have as many elements
// as s.keys.
func (t *Table) setSchema(s *schema) {
	t.schema = s
	for i, ix := range t.indexes {
		ix.indexKey = &s.keys[i]
	}
}

// setMeta adopts a valid definition, like setSchema. If there is an error it
// changes nothing.
func (t *Table) setMeta(m tableMeta) error {
	s, err := newSchema(m)
	if err == nil {
		t.setSchema(s)
	}
	return err
}

// newSchema prepares a valid definition. m must not be modified afterwards.
func newSchema(m tableMeta) (*schema, error) {
	t := &schema{meta: m, serialPos: -1, decoders: new(sync.Map)}
	pos := make([]int, len(m.Fields)) // position within the record
	for i, f := range m.Fields {
		if f.Dropped == 0 {
			pos[i] = len(t.live)
			if f.Serial {
				t.serialPos = pos[i]
			}
			if f.Ref != "" {
				t.refs = append(t.refs, ref{f.Name, pos[i], f.Ref, f.Cascade})
			}
			t.live = append(t.live, i)
			t.columns = append(t.columns, f.Name)
		}
	}
	key := func(parts []partMeta) (k keySpec) {
		for _, p := range parts {
			f := m.Fields[p.Field]
			k.spec = append(k.spec, keyenc.Field{Name: f.Name, Kind: f.Kind, Desc: p.Desc, Nullable: f.Nullable, Text: p.Text})
			k.pos = append(k.pos, pos[p.Field])
		}
		return k
	}
	t.pk = key(m.Key)
	for _, im := range m.Indexes {
		cols := key(im.Parts)
		t.keys = append(t.keys, indexKey{im.Name, im.Unique, cols, slices.Concat(cols.spec, t.pk.spec)})
	}
	t.columns = slices.Clip(t.columns) // whoever appends to Columns gets a copy
	d, err := t.decoder(m.Version)
	if err != nil {
		return nil, err
	}
	t.current, t.layout = d, d.layout
	return t, nil
}

func (t *schema) decoder(version uint16) (*decoder, error) {
	if t.current != nil && version == t.meta.Version {
		return t.current, nil
	}
	if d, ok := t.decoders.Load(version); ok {
		return d.(*decoder), nil
	}
	if version == 0 || version > t.meta.Version {
		return nil, fmt.Errorf("%w: record with schema version %d", ErrCorrupt, version)
	}
	var types []record.Type
	at := map[int]int{}
	for i, f := range t.meta.Fields {
		if f.inVersion(version) {
			at[i] = len(types)
			types = append(types, record.Type{Name: f.Name, Kind: f.Kind, Nullable: f.Nullable})
		}
	}
	d := &decoder{layout: record.NewLayout(version, types)}
	for _, i := range t.live {
		src, def := -1, any(nil)
		if p, ok := at[i]; ok {
			src = p
		} else {
			var err error
			if def, err = t.meta.Fields[i].defaultValue(); err != nil {
				return nil, err
			}
		}
		d.src, d.defs = append(d.src, src), append(d.defs, def)
	}
	t.decoders.Store(version, d)
	return d, nil
}

func (t *schema) decode(rec []byte) ([]any, error) {
	version, err := record.Version(rec)
	if err != nil {
		return nil, err
	}
	d, err := t.decoder(version)
	if err != nil {
		return nil, err
	}
	row := make([]any, len(d.src))
	for i, src := range d.src {
		if src < 0 {
			row[i] = d.defs[i]
			if b, ok := row[i].([]byte); ok {
				row[i] = bytes.Clone(b)
			}
		} else if row[i], err = d.layout.Get(rec, src); err != nil {
			return nil, err
		}
	}
	return row, nil
}

// Columns returns the names of the fields in the order of the records. It must
// not be modified.
func (t *Table) Columns() []string { return t.columns }

// Def returns the current definition.
func (t *Table) Def() (Def, error) { return t.meta.def() }

func (t *Table) usable() error {
	if t.dropped {
		return fmt.Errorf("%w: %q has been dropped", ErrNoTable, t.meta.Name)
	}
	return t.tx.err
}

func (t *Table) writable() error {
	if err := t.tx.writable(); err != nil {
		return err
	}
	return t.usable()
}

// changed tells whether the definition has to be saved again. The counter is
// checked separately: if the root already belonged to this transaction,
// inserting does not change it.
func (t *Table) changed() bool {
	if t.meta.Root != t.primary.Root() || t.meta.Serial != t.serial {
		return true
	}
	for i, ix := range t.indexes {
		if t.meta.Indexes[i].Root != ix.tree.Root() {
			return true
		}
	}
	return false
}

// save writes the definition, with the current roots, to the catalog.
func (t *Table) save() error {
	s := *t.schema // the one there is may be in use by others
	s.meta = s.meta.clone()
	s.meta.Root, s.meta.Serial = t.primary.Root(), t.serial
	for i, ix := range t.indexes {
		s.meta.Indexes[i].Root = ix.tree.Root()
	}
	b, err := s.meta.marshal()
	if err == nil {
		err = t.tx.cat.Put([]byte(s.meta.Name), b)
	}
	if err != nil {
		return t.tx.fail(err)
	}
	t.setSchema(&s)
	t.tx.cache.put(b, &s)
	return nil
}

// pageKey checks that a key fits with this page size.
func (t *Table) pageKey(key []byte, what string) error {
	if m := btree.MaxKey(t.tx.r.PageSize()); len(key) > m {
		return fmt.Errorf("%w: %s is %d bytes long (maximum %d)", btree.ErrKeyTooLarge, what, len(key), m)
	}
	return nil
}

// encodePK encodes the primary key of a record being looked up.
func (t *Table) encodePK(vals []any) ([]byte, error) {
	if len(vals) != len(t.pk.spec) {
		return nil, fmt.Errorf("%w: the primary key has %d fields and %d values were given", ErrBadRow, len(t.pk.spec), len(vals))
	}
	return t.pk.spec.EncodeSearch(nil, vals...)
}

// entry returns the index entry of a record and how many of its bytes are the
// indexed fields.
func (t *Table) entry(ix *index, row []any, pk []byte) ([]byte, int, error) {
	k, err := ix.cols.encode(row)
	if err != nil {
		return nil, 0, err
	}
	n := len(k)
	k = append(k, pk...)
	return k, n, t.pageKey(k, fmt.Sprintf("the entry of index %q", ix.name))
}

// checkUnique checks that no other record has the same values.
func (t *Table) checkUnique(ix *index, row []any, entry []byte, n int) error {
	if !ix.unique || ix.cols.hasNull(row) {
		return nil
	}
	taken, err := ix.taken(entry, n)
	if taken {
		return t.duplicate(ix, row)
	}
	return err
}

// taken tells whether there is some other entry with the same first n bytes.
func (ix *index) taken(entry []byte, n int) (bool, error) {
	c := ix.tree.Cursor()
	for ok := c.Seek(entry[:n]); ok && bytes.HasPrefix(c.Key(), entry[:n]); ok = c.Next() {
		if !bytes.Equal(c.Key(), entry) {
			return true, nil
		}
	}
	return false, c.Err()
}

// Get returns the record with this primary key, or ErrNotFound.
func (t *Table) Get(pk ...any) ([]any, error) {
	if err := t.usable(); err != nil {
		return nil, err
	}
	key, err := t.encodePK(pk)
	if err != nil {
		return nil, err
	}
	rec, ok, err := t.primary.Get(key)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotFound
	}
	return t.decode(rec)
}

type writeMode int

const (
	modeInsert writeMode = iota
	modeUpdate
	modeUpsert
)

// Insert adds a record. It returns ErrDuplicate if its primary key or that of a
// unique index is already there.
func (t *Table) Insert(row ...any) error { return t.write(row, modeInsert) }

// InsertSerial is like Insert and returns the value that the Serial field got.
// If the table has none, it returns ErrNoSerial.
func (t *Table) InsertSerial(row ...any) (int64, error) {
	if t.serialPos < 0 {
		return 0, ErrNoSerial
	}
	row, err := t.assignSerial(row)
	if err != nil {
		return 0, err
	}
	if err := t.write(row, modeInsert); err != nil {
		return 0, err
	}
	return serialValue(row[t.serialPos]), nil
}

// assignSerial returns row with the next value in the Serial field if it holds
// nil. The counter does not move forward until the record has been written.
func (t *Table) assignSerial(row []any) ([]any, error) {
	p := t.serialPos
	if p < 0 || p >= len(row) || row[p] != nil {
		return row, nil
	}
	if t.serial == math.MaxInt64 {
		return nil, ErrSerialFull
	}
	row = slices.Clone(row) // the slice belongs to the caller
	row[p] = t.serial + 1
	return row, nil
}

// LastSerial returns the last value of the Serial field, or 0 if there is none.
func (t *Table) LastSerial() int64 { return t.serial }

// AdvanceSerial makes the numbering of the Serial field go on after n. If it is
// already past n, it does nothing: it never goes back.
func (t *Table) AdvanceSerial(n int64) error {
	if err := t.writable(); err != nil {
		return err
	}
	if t.serialPos < 0 {
		return ErrNoSerial
	}
	t.serial = max(t.serial, n)
	return nil
}

// serialValue converts a value already known to be Int64.
func serialValue(v any) int64 {
	n, _ := keyenc.Normalize(keyenc.Int64, v)
	return n.(int64)
}

// Update replaces the record with the same primary key, or returns ErrNotFound.
// To change the primary key, the record has to be deleted and inserted.
func (t *Table) Update(row ...any) error { return t.write(row, modeUpdate) }

// Upsert inserts the record or replaces the one with the same primary key. A
// nil in the Serial field asks for a new value, as in Insert.
func (t *Table) Upsert(row ...any) error { return t.write(row, modeUpsert) }

func (t *Table) write(row []any, mode writeMode) error {
	if err := t.writable(); err != nil {
		return err
	}
	if mode != modeUpdate {
		var err error
		if row, err = t.assignSerial(row); err != nil {
			return err
		}
	}
	rec, err := t.layout.Append(nil, row)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrBadRow, err)
	}
	if len(rec) > btree.MaxValue {
		return fmt.Errorf("%w: the record is %d bytes long (maximum %d)", btree.ErrValueTooLarge, len(rec), btree.MaxValue)
	}
	pk, err := t.pk.encode(row)
	if err == nil {
		err = t.pageKey(pk, "the primary key")
	}
	if err != nil {
		return err
	}
	oldRec, exists, err := t.primary.Get(pk)
	switch {
	case err != nil:
		return err
	case exists && mode == modeInsert:
		return t.duplicate(nil, row)
	case !exists && mode == modeUpdate:
		return ErrNotFound
	}
	var oldRow []any
	if exists {
		if oldRow, err = t.decode(oldRec); err != nil {
			return err
		}
	}

	// First everything is checked; then it is modified.
	type change struct {
		ix       *index
		old, new []byte
	}
	var changes []change
	for _, ix := range t.indexes {
		ch := change{ix: ix}
		var n int
		if ch.new, n, err = t.entry(ix, row, pk); err != nil {
			return err
		}
		if exists {
			if ch.old, _, err = t.entry(ix, oldRow, pk); err != nil {
				return err
			}
			if bytes.Equal(ch.old, ch.new) {
				continue
			}
		}
		if err := t.checkUnique(ix, row, ch.new, n); err != nil {
			return err
		}
		changes = append(changes, ch)
	}
	for _, r := range t.refs {
		if err := t.checkRef(r, row, pk); err != nil {
			return err
		}
	}

	if err := t.primary.Put(pk, rec); err != nil {
		return t.tx.fail(err)
	}
	for _, ch := range changes {
		if ch.old != nil {
			if err := t.removeEntry(ch.ix, ch.old); err != nil {
				return err
			}
		}
		if err := ch.ix.tree.Put(ch.new, nil); err != nil {
			return t.tx.fail(err)
		}
	}
	if t.serialPos >= 0 {
		t.serial = max(t.serial, serialValue(row[t.serialPos]))
	}
	return nil
}

func (t *Table) removeEntry(ix *index, entry []byte) error {
	found, err := ix.tree.Delete(entry)
	if err == nil && !found {
		err = fmt.Errorf("%w: an entry is missing from index %q", ErrCorrupt, ix.name)
	}
	return t.tx.fail(err)
}

// Delete deletes the record with this primary key, or returns ErrNotFound. It
// also deletes those that refer to it with Field.Cascade, and those that refer
// to these. If any other one refers to it, it returns ErrInUse and deletes
// nothing.
func (t *Table) Delete(pk ...any) error { return t.DeleteAll(pk) }

// DeleteAll deletes the records with these primary keys at once, or none if
// there is an error. It is like Delete with each of them, but they can refer to
// each other, in any order.
func (t *Table) DeleteAll(pks ...[]any) error {
	if err := t.writable(); err != nil {
		return err
	}
	list, err := t.closure(pks)
	if err != nil {
		return err
	}
	for _, id := range list {
		if err := id.remove(); err != nil {
			return t.tx.fail(err)
		}
	}
	return nil
}

// remove deletes a record and its index entries.
func (id recordID) remove() error {
	t, pk := id.t, []byte(id.pk)
	if len(t.indexes) > 0 {
		row, err := id.load()
		if err != nil {
			return err
		}
		for _, ix := range t.indexes {
			entry, _, err := t.entry(ix, row, pk)
			if err != nil {
				return err
			}
			if err := t.removeEntry(ix, entry); err != nil {
				return err
			}
		}
	}
	found, err := t.primary.Delete(pk)
	if err == nil && !found {
		err = id.missing()
	}
	return err
}

// ---------------------------------------------------------------- schema

func (t *Table) index(name string) int {
	return slices.IndexFunc(t.indexes, func(ix *index) bool { return ix.name == name })
}

// alter validates the new definition, adopts it and saves it. If it is not
// valid, the table stays as it was.
func (t *Table) alter(m tableMeta) error {
	if err := m.validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrSchema, err)
	}
	if err := t.setMeta(m); err != nil {
		return t.tx.fail(err)
	}
	t.tx.refs = nil
	return t.save()
}

// AddIndex creates an index and fills it with the existing records. If there
// are duplicates in a Unique one, it returns ErrDuplicate and the table stays
// the same.
func (t *Table) AddIndex(d Index) error {
	if err := t.writable(); err != nil {
		return err
	}
	if t.index(d.Name) >= 0 {
		return fmt.Errorf("%w: %q", ErrIndexExists, d.Name)
	}
	m := t.meta.clone()
	im, err := m.newIndex(d)
	m.Indexes = append(m.Indexes, im)
	if err == nil {
		err = m.validate()
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSchema, err)
	}
	old := t.meta
	ix := &index{tree: t.tx.tree(0)}
	t.indexes = append(t.indexes, ix)
	if err := t.setMeta(m); err != nil {
		return t.tx.fail(err)
	}
	if err := t.fill(ix); err != nil {
		// It is undone. If the tree failed halfway Drop detects it, and then the
		// transaction is no longer usable.
		t.indexes = t.indexes[:len(t.indexes)-1]
		if e := ix.tree.Drop(); e != nil {
			t.tx.fail(e)
		}
		if e := t.setMeta(old); e != nil {
			t.tx.fail(e)
		}
		return err
	}
	return t.save()
}

// fillBatch is roughly how many bytes of entries fill sorts in memory.
var fillBatch = 32 << 20

// fill fills a new index. The entries come out in the order of the primary key,
// which in the index can be any order: inserted like that, each one would end
// up in a different page. That is why they are inserted sorted, in batches.
func (t *Table) fill(ix *index) error {
	type item struct {
		entry []byte
		n     int // bytes that cannot be repeated; 0 = none
	}
	var batch []item
	size := 0
	flush := func() error {
		slices.SortFunc(batch, func(a, b item) int { return bytes.Compare(a.entry, b.entry) })
		for _, it := range batch {
			if it.n > 0 {
				taken, err := ix.taken(it.entry, it.n)
				if err != nil {
					return err
				}
				if taken {
					row, err := recordID{t, string(it.entry[it.n:])}.load()
					if err != nil {
						return err
					}
					return t.duplicate(ix, row)
				}
			}
			if err := ix.tree.Put(it.entry, nil); err != nil {
				return err
			}
		}
		clear(batch)
		batch, size = batch[:0], 0
		return nil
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
		entry, n, err := t.entry(ix, row, c.Key())
		if err != nil {
			return err
		}
		if !ix.unique || ix.cols.hasNull(row) {
			n = 0
		}
		batch = append(batch, item{entry, n})
		if size += cap(entry) + 32; size >= fillBatch { // 32: the item
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := c.Err(); err != nil {
		return err
	}
	return flush()
}

// DropIndex drops an index. If a field with Ref needs it, it returns ErrSchema.
func (t *Table) DropIndex(name string) error {
	if err := t.writable(); err != nil {
		return err
	}
	i := t.index(name)
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrNoIndex, name)
	}
	m := t.meta.clone()
	m.Indexes = slices.Delete(m.Indexes, i, i+1)
	if err := m.validate(); err != nil { // before touching anything
		return fmt.Errorf("%w: %w", ErrSchema, err)
	}
	if err := t.indexes[i].tree.Drop(); err != nil {
		return t.tx.fail(err)
	}
	t.indexes = slices.Delete(t.indexes, i, i+1)
	return t.alter(m)
}

// RenameIndex changes the name of an index, without rebuilding it.
func (t *Table) RenameIndex(old, name string) error {
	if err := t.writable(); err != nil {
		return err
	}
	i := t.index(old)
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrNoIndex, old)
	}
	if old != name && t.index(name) >= 0 {
		return fmt.Errorf("%w: %q", ErrIndexExists, name)
	}
	m := t.meta.clone()
	m.Indexes[i].Name = name
	return t.alter(m)
}

// AddField adds a field at the end. It does not rewrite any record: the
// existing ones take the Default value, which is mandatory if the field is not
// Nullable.
func (t *Table) AddField(f Field) error {
	if err := t.writable(); err != nil {
		return err
	}
	m := t.meta.clone()
	if err := m.nextVersion(); err != nil {
		return err
	}
	fm, err := newFieldMeta(f, m.Version)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSchema, err)
	}
	m.Fields = append(m.Fields, fm)
	return t.alter(m)
}

// RenameField changes the name of a field, also if it is in a key or has a Ref.
// It touches neither the records nor the indexes, so it costs the same however
// large the table is. An index with the same name as the field keeps its own:
// see RenameIndex.
func (t *Table) RenameField(old, name string) error {
	if err := t.writable(); err != nil {
		return err
	}
	m := t.meta.clone()
	i := m.field(old)
	if i < 0 {
		return fmt.Errorf("%w: there is no field %q", ErrSchema, old)
	}
	m.Fields[i].Name = name
	return t.alter(m)
}

// SetTime tells whether an Int64 field is a date, like Field.Time. It touches
// neither the records nor the indexes.
func (t *Table) SetTime(field string, isTime bool) error {
	if err := t.writable(); err != nil {
		return err
	}
	m := t.meta.clone()
	i := m.field(field)
	if i < 0 {
		return fmt.Errorf("%w: there is no field %q", ErrSchema, field)
	}
	if m.Fields[i].Time == isTime {
		return nil
	}
	m.Fields[i].Time = isTime
	return t.alter(m)
}

// DropField removes a field that is not in any key. It does not rewrite any
// record: the old bytes stay there until the record is written again.
func (t *Table) DropField(name string) error {
	if err := t.writable(); err != nil {
		return err
	}
	m := t.meta.clone()
	i := m.field(name)
	if i < 0 {
		return fmt.Errorf("%w: there is no field %q", ErrSchema, name)
	}
	if err := m.nextVersion(); err != nil {
		return err
	}
	m.Fields[i].Dropped = m.Version
	return t.alter(m)
}
