package table

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/jncss/goisam/internal/btree"
	"github.com/jncss/goisam/internal/keyenc"
	"github.com/jncss/goisam/internal/pager"
)

// SalvageReport tells what Salvage has saved and what it has not.
type SalvageReport struct {
	Tables []*SalvagedTable
	Lost   []string // tables whose name is known, but not their definition
	// Catalog tells that a part of the catalog is lost: there could be more
	// tables.
	Catalog bool
}

// SalvagedTable is a table of a SalvageReport.
type SalvagedTable struct {
	Name string
	Key  []string // the fields of the primary key
	// OldTable tells that the whole table is as it was before the last commit.
	OldTable bool
	Saved    int // records saved
	Old      int // those of them that are as they were before the last commit
	// Missing has the keys of the records known to be lost. With Exact, there are
	// no others.
	Missing [][]any
	Exact   bool
	// Gaps are the places where, without Exact, there could be more records.
	Gaps []SalvageGap
	Refs []SalvagedRef // references that could not be kept
}

// SalvageGap is what there was between two keys. nil = from the beginning, or
// to the end.
type SalvageGap struct{ After, Before []any }

// SalvagedRef is a reference that some record does not comply with now.
type SalvagedRef struct {
	Field, Table string
	Err          error
}

// Salvage writes to dst, which must be empty, all that can be read of src. It
// inserts the records again, so the indexes of dst are always right.
//
// What cannot be read in the last state is looked for in the one before the last
// commit: the last pages written, which are the ones most often lost, are not
// in it. The indexes tell which records there should be.
//
// It does not look for loose pages: the old ones keep their checksum until they
// are reused, and would bring back records that had been deleted or changed.
func Salvage(src *pager.Salvage, dst *pager.Pager) (*SalvageReport, error) {
	s := &salvage{states: src.States(), cats: make([]*salvagedCatalog, len(src.States())), p: dst}
	if err := s.begin(); err != nil {
		return nil, err
	}
	defer func() { s.tx.Rollback() }() // after the Commit it does nothing
	if err := s.choose(); err != nil {
		return nil, err
	}
	for _, t := range s.tables {
		if err := s.table(t); err != nil {
			return nil, fmt.Errorf("table %q: %w", t.s.meta.Name, err)
		}
	}
	if err := s.tx.Commit(); err != nil {
		return nil, err
	}
	for _, t := range s.tables {
		for _, r := range t.s.refs {
			if err := s.ref(t, r); err != nil {
				return nil, err
			}
		}
	}
	return &s.report, nil
}

type salvage struct {
	states []*pager.Snapshot
	cats   []*salvagedCatalog // one per state; nil = not read yet
	p      *pager.Pager
	tx     *Tx
	n      int // bytes written in tx
	tables []*salvaged
	report SalvageReport
}

// salvagedCatalog is what can be read of the catalog of a state.
type salvagedCatalog struct {
	tables map[string]*schema
	lost   []keyRange
}

// salvaged is a table being saved.
type salvaged struct {
	s     *schema
	state int // where s comes from
	out   *SalvagedTable
	dst   *Table
}

func (s *salvage) begin() (err error) {
	s.n = 0
	s.tx, err = BeginWrite(s.p, nil)
	return err
}

// catalog reads the definitions of a state, and tells what is lost of them.
func (s *salvage) catalog(i int) (*salvagedCatalog, error) {
	if s.cats[i] != nil {
		return s.cats[i], nil
	}
	c := &salvagedCatalog{tables: map[string]*schema{}}
	st := s.states[i]
	err := btree.Salvage(st, st.Root(), nil, nil, func(key, val []byte) error {
		if sch, err := loadSchema(key, val); err != nil {
			c.lost = append(c.lost, single(key))
		} else {
			c.tables[string(key)] = sch
		}
		return nil
	}, func(l btree.Lost) error {
		c.lost = append(c.lost, rangeOf(l))
		return nil
	})
	s.cats[i] = c
	return c, err
}

// choose decides which tables are saved, and from which state: the last one that
// has their definition.
func (s *salvage) choose() error {
	lost := []keyRange{{nil, nil}} // what is still not known
	for i := 0; i < len(s.states) && len(lost) > 0; i++ {
		c, err := s.catalog(i)
		if err != nil {
			return err
		}
		for name, sch := range c.tables {
			if inRanges(lost, []byte(name)) {
				s.tables = append(s.tables, &salvaged{s: sch, state: i})
			}
		}
		var next []keyRange
		for _, r := range c.lost {
			if slices.ContainsFunc(lost, r.overlaps) {
				next = append(next, r)
			}
		}
		lost = next
	}
	for _, r := range lost {
		if r.one() {
			s.report.Lost = append(s.report.Lost, string(r.lo))
		} else {
			s.report.Catalog = true
		}
	}
	slices.SortFunc(s.tables, func(a, b *salvaged) int { return cmp.Compare(a.s.meta.Name, b.s.meta.Name) })
	return nil
}

func loadSchema(key, val []byte) (*schema, error) {
	m, err := unmarshalMeta(val)
	if err != nil {
		return nil, err
	}
	if m.Name != string(key) {
		return nil, ErrCorrupt
	}
	return newSchema(m)
}

// table saves the records of a table, in three steps: those that can be read,
// which ones are missing according to the indexes, and those of them that are in
// an older state.
func (s *salvage) table(t *salvaged) error {
	m := &t.s.meta
	t.out = &SalvagedTable{Name: m.Name, OldTable: t.state > 0}
	for _, p := range m.Key {
		t.out.Key = append(t.out.Key, m.Fields[p.Field].Name)
	}
	s.report.Tables = append(s.report.Tables, t.out)
	d, err := m.def()
	if err != nil {
		return err
	}
	for i := range d.Fields { // they are set at the end, when all the records are there
		d.Fields[i].Ref, d.Fields[i].Cascade = "", false
	}
	if t.dst, err = s.tx.CreateTable(d); err != nil {
		return err
	}
	if t.s.serialPos >= 0 {
		if err := t.dst.AdvanceSerial(m.Serial); err != nil {
			return err
		}
	}

	var lost []keyRange
	var prev []byte // the last key that could be read
	open := false   // there is a gap after prev
	err = btree.Salvage(s.states[t.state], m.Root, nil, nil, func(key, val []byte) error {
		ok, err := s.insert(t, key, val)
		if err != nil {
			return err
		}
		if !ok {
			lost = append(lost, single(key))
		}
		if open {
			t.out.Gaps = append(t.out.Gaps, SalvageGap{t.key(prev), t.key(key)})
			open = false
		}
		prev = key
		return nil
	}, func(l btree.Lost) error {
		lost = append(lost, rangeOf(l))
		open = open || l.Key == nil
		return nil
	})
	if err != nil {
		return err
	}
	if open {
		t.out.Gaps = append(t.out.Gaps, SalvageGap{t.key(prev), nil})
	}
	if len(lost) == 0 {
		t.out.Exact = true
		return nil
	}

	missing, exact, err := s.expected(t, lost)
	if err != nil {
		return err
	}
	if t.out.Exact = exact; exact {
		t.out.Gaps = nil
	}
	if err := s.older(t, lost, missing); err != nil {
		return err
	}
	keys := make([]string, 0, len(missing))
	for k := range missing {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if v := t.key([]byte(k)); v != nil {
			t.out.Missing = append(t.out.Missing, v)
		}
	}
	return nil
}

// key decodes a primary key, or returns nil.
func (t *salvaged) key(k []byte) []any {
	if k == nil {
		return nil
	}
	v, err := t.s.pk.spec.Decode(k)
	if err != nil {
		return nil
	}
	return v
}

// insert saves a record, unless it is not right.
func (s *salvage) insert(t *salvaged, key, val []byte) (bool, error) {
	row, err := t.s.decode(val)
	if err != nil {
		return false, nil
	}
	if pk, err := t.s.pk.encode(row); err != nil || !bytes.Equal(pk, key) {
		return false, nil
	}
	if err := t.dst.Insert(row...); err != nil {
		// The foreseeable errors, such as a repeated unique value in a record of the
		// older state, leave the transaction as it was.
		if s.tx.err != nil || !foreseeable(err) {
			return false, err
		}
		return false, nil
	}
	t.out.Saved++
	if s.n += len(key) + len(val); s.n < copyBatch {
		return true, nil
	}
	if err := s.tx.Commit(); err != nil {
		return false, err
	}
	if err := s.begin(); err != nil {
		return false, err
	}
	t.dst, err = s.tx.Table(t.s.meta.Name)
	return true, err
}

func foreseeable(err error) bool {
	for _, e := range []error{ErrDuplicate, ErrBadRow, btree.ErrKeyTooLarge, btree.ErrValueTooLarge, keyenc.ErrKeyTooLarge, keyenc.ErrType} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// expected returns the keys within lost that are in the indexes. If any of them
// could be read whole, they are all there are (exact).
func (s *salvage) expected(t *salvaged, lost []keyRange) (keys map[string]bool, exact bool, err error) {
	keys = map[string]bool{}
	exact = !slices.ContainsFunc(lost, func(r keyRange) bool { return !r.one() })
	for _, r := range lost {
		if r.one() {
			keys[string(r.lo)] = true
		}
	}
	for i, im := range t.s.meta.Indexes {
		whole := true
		err := btree.Salvage(s.states[t.state], im.Root, nil, nil, func(entry, _ []byte) error {
			n, err := t.s.keys[i].cols.spec.PrefixLen(entry)
			if err != nil {
				whole = false
			} else if inRanges(lost, entry[n:]) {
				keys[string(entry[n:])] = true
			}
			return nil
		}, func(btree.Lost) error {
			whole = false
			return nil
		})
		if err != nil {
			return nil, false, err
		}
		exact = exact || whole
	}
	return keys, exact, nil
}

// older looks for what is lost in the older states, and takes from missing what
// it finds.
func (s *salvage) older(t *salvaged, lost []keyRange, missing map[string]bool) error {
	for i := t.state + 1; i < len(s.states); i++ {
		c, err := s.catalog(i)
		if err != nil {
			return err
		}
		old := c.tables[t.s.meta.Name]
		if old == nil || !sameRecords(&old.meta, &t.s.meta) {
			continue
		}
		for _, r := range lost {
			err := btree.Salvage(s.states[i], old.meta.Root, r.lo, r.hi, func(key, val []byte) error {
				if t.out.Exact && !missing[string(key)] {
					return nil // the last commit deleted it
				}
				ok, err := s.insert(t, key, val)
				if ok {
					t.out.Old++
					delete(missing, string(key))
				} else if err == nil {
					missing[string(key)] = true
				}
				return err
			}, func(btree.Lost) error { return nil })
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// sameRecords tells whether the records of old can be read with the definition
// now: it is the same table, perhaps with more fields.
func sameRecords(old, now *tableMeta) bool {
	if old.Version > now.Version || len(old.Fields) > len(now.Fields) || !slices.Equal(old.Key, now.Key) {
		return false
	}
	for i, f := range old.Fields {
		if g := now.Fields[i]; f.Kind != g.Kind || f.Nullable != g.Nullable || f.Added != g.Added {
			return false
		}
	}
	return true
}

// ref sets a reference, if all the records comply with it.
func (s *salvage) ref(t *salvaged, r ref) error {
	if err := s.begin(); err != nil {
		return err
	}
	dst, err := s.tx.Table(t.s.meta.Name)
	if err != nil {
		return err
	}
	err = dst.AddRef(r.name, r.to, r.cascade)
	if errors.Is(err, ErrNoRef) || errors.Is(err, ErrNoTable) || errors.Is(err, ErrSchema) {
		t.out.Refs = append(t.out.Refs, SalvagedRef{r.name, r.to, err})
		return s.tx.Rollback()
	}
	if err != nil {
		return err
	}
	return s.tx.Commit()
}

// keyRange is the keys in [lo, hi) (nil hi = no limit).
type keyRange struct{ lo, hi []byte }

// single is the range of one key: the next possible one has a zero more.
func single(k []byte) keyRange { return keyRange{k, append(bytes.Clone(k), 0)} }

func (r keyRange) one() bool {
	return r.hi != nil && len(r.hi) == len(r.lo)+1 && r.hi[len(r.lo)] == 0 && bytes.HasPrefix(r.hi, r.lo)
}

func (r keyRange) overlaps(o keyRange) bool {
	return (r.hi == nil || bytes.Compare(o.lo, r.hi) < 0) && (o.hi == nil || bytes.Compare(r.lo, o.hi) < 0)
}

func rangeOf(l btree.Lost) keyRange {
	if l.Key != nil {
		return single(l.Key)
	}
	return keyRange{l.Lo, l.Hi}
}

// inRanges tells whether some of the ranges, which are sorted, has the key.
func inRanges(rs []keyRange, k []byte) bool {
	i := sort.Search(len(rs), func(i int) bool { return rs[i].hi == nil || bytes.Compare(k, rs[i].hi) < 0 })
	return i < len(rs) && bytes.Compare(k, rs[i].lo) >= 0
}
