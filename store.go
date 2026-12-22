package goisam

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
)

// Store is a table seen as a collection of T structs.
//
// Each method runs in its own transaction. To do several operations in a single
// one, within an Update or a View, use With:
//
//	err := db.Update(func(tx *goisam.Tx) error {
//		clients := clients.With(tx)
//		...
//	})
//
// Within an Update, a Store without With returns ErrNeedWith: writing to it
// would wait for itself, and reading it would not see the changes of the
// transaction. (From another goroutine it is not detected.) OpenAll saves you
// these Withs.
type Store[T any] struct {
	db *DB
	tx *Tx // nil = one transaction per operation
	m  *model
}

// Validator is a struct that knows whether it can be saved. If T or *T is one,
// Insert, Update, Modify, Upsert and Query.Update call Validate before saving
// each record. If it returns an error, the record is not saved, and the error is
// also ErrInvalid.
//
// With a pointer receiver, Validate can also fix the record, for example by
// trimming spaces. A serial field is still zero. It must not use the database.
// It is not called when reading.
//
// If the signature is not exactly this one, the method is not called. The
// compiler checks it with:
//
//	var _ goisam.Validator = (*Client)(nil)
type Validator interface{ Validate() error }

// validate calls the Validate of rec, which is a *T, if it has one.
func validate(rec any) error {
	if v, ok := rec.(Validator); ok {
		if err := v.Validate(); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}
	return nil
}

// OpenStore opens table name to store T structs in it, and creates it if it
// does not exist.
//
// Each exported field of T is a field of the table. The tag
// goisam:"name,options" changes its name (by default, the Go one) and adds
// options to it; goisam:"-" ignores it. The options are:
//
//	key          is part of the primary key (at least one field)
//	serial       if it is 0 when inserting, it takes the next number (int or int64)
//	index        has an index
//	index=name   is part of the index name, which can have several fields
//	unique       like index, but without repeated values; also unique=name
//	json         is stored as JSON; it works for any type
//	ref=table    must be the primary key of a record of that table; with
//	             ref=table:cascade, deleting that one also deletes this one
//	was=name     the name it had before: if the table still has it, it is
//	             renamed and the data is kept
//
// key, index and unique can be followed by the position within the key
// (otherwise, the order is that of the struct) and by :desc for descending
// order. For example: index=city_name:2 or key:desc. With :text, the index of a
// string ignores case and accents (see Fold): index:text, unique:text,
// index=name:2:text.
//
// Integers, floats, string, bool, []byte, time.Time and the types defined from
// these are supported. A pointer to any of them allows nil (NULL). time.Time is
// stored with microsecond precision and read in UTC. A nil []byte is read as
// empty. The fields of embedded structs count as if they belonged to T.
//
// If the table does not exist it is created, unless the file was opened with
// MustExist: then it returns ErrNoTable. If it exists, it is adapted to T: new fields are added (with
// the zero value in the existing records) and indexes are created, rebuilt or
// dropped. Fields of the table that are not in T are kept; to change the name
// of one without losing its data, use was. Changing the primary
// key, the type of a field or whether it is a pointer gives ErrSchema.
//
// The table does not keep the size of the numbers: changing an int64 to an int8
// is accepted without looking at the records, and it is reading one whose value
// does not fit that gives ErrSchema.
func OpenStore[T any](db *DB, name string) (*Store[T], error) {
	m, err := newModel(name, reflect.TypeFor[T]())
	if err != nil {
		return nil, err
	}
	if err := db.syncTables(m.sync); err != nil {
		return nil, err
	}
	return &Store[T]{db: db, m: m}, nil
}

// With returns the same Store bound to a transaction.
func (s *Store[T]) With(tx *Tx) *Store[T] { return &Store[T]{db: s.db, tx: tx, m: s.m} }

// errOtherDB prevents reading or writing another file without noticing.
var errOtherDB = fmt.Errorf("%w: the transaction given to With belongs to another DB", ErrNeedWith)

func (s *Store[T]) run(own func(func(*Tx) error) error, f func(t *Table) error) error {
	g := func(tx *Tx) error {
		t, err := tx.Table(s.m.def.Name)
		if err != nil {
			return err
		}
		return f(t)
	}
	if s.tx != nil {
		if s.tx.db != s.db {
			return errOtherDB
		}
		return g(s.tx)
	}
	return own(g)
}

// columns tells which field of T each field of the table is; -1 if there is
// none. It must not be modified.
func (m *model) columns(t *Table) ([]int, error) {
	names := t.Columns()
	// It is needed for each record. The list is the same one, not only equal, for
	// as long as the schema does not change.
	if c := m.last.Load(); c != nil && len(c.names) == len(names) && &c.names[0] == &names[0] {
		return c.cols, nil
	}
	cols, found := make([]int, len(names)), 0
	for i, name := range names {
		if p, ok := m.byName[name]; ok {
			cols[i] = p
			found++
		} else {
			cols[i] = -1
		}
	}
	if found != len(m.fields) {
		return nil, fmt.Errorf("%w: table %q lacks fields of %v", ErrSchema, m.def.Name, m.typ)
	}
	m.last.Store(&columnMap{names, cols})
	return cols, nil
}

func (m *model) toStruct(t *Table, row []any, dst reflect.Value) error {
	cols, err := m.columns(t)
	if err != nil {
		return err
	}
	for i, p := range cols {
		if p >= 0 {
			f := &m.fields[p]
			if err := f.decode(dst.FieldByIndex(f.path), row[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

// toRow converts a struct to a record. The fields that are not in T are left
// nil and their positions are returned.
func (m *model) toRow(t *Table, v reflect.Value) (row []any, unknown []int, err error) {
	cols, err := m.columns(t)
	if err != nil {
		return nil, nil, err
	}
	row = make([]any, len(cols))
	for i, p := range cols {
		if p < 0 {
			unknown = append(unknown, i)
			continue
		}
		f := &m.fields[p]
		if row[i], err = f.encode(v.FieldByIndex(f.path)); err != nil {
			return nil, nil, err
		}
	}
	return row, unknown, nil
}

// serialField returns the serial field of v if there is one and it is still
// zero.
func (m *model) serialField(v reflect.Value) (reflect.Value, bool) {
	if m.serial < 0 {
		return v, false
	}
	f := v.FieldByIndex(m.fields[m.serial].path)
	return f, f.IsZero()
}

func (m *model) insert(t *Table, v reflect.Value) error {
	row, unknown, err := m.toRow(t, v)
	if err != nil {
		return err
	}
	if len(unknown) > 0 {
		d, err := t.Def()
		if err != nil {
			return err
		}
		for _, i := range unknown {
			if f := d.Fields[i]; !f.Nullable && !f.Serial {
				row[i] = zeroValue(f.Kind)
			}
		}
	}
	field, auto := m.serialField(v)
	if !auto {
		return m.explainUnknown(t.Insert(row...))
	}
	for i, name := range t.Columns() {
		if name == m.fields[m.serial].name {
			row[i] = nil
		}
	}
	id, err := t.InsertSerial(row...)
	if err != nil {
		return m.explainUnknown(err)
	}
	field.SetInt(id)
	return nil
}

// explainUnknown adds to the error of an insertion that the culprit is a field
// that T does not have, which is otherwise hard to guess.
func (m *model) explainUnknown(err error) error {
	var c *ConflictError
	if errors.As(err, &c) && c.Table == m.def.Name {
		for _, name := range c.Fields {
			if _, ok := m.byName[name]; !ok {
				return fmt.Errorf("%w (%v does not have field %q, which is still unique or ref in the table: "+
					"open it once with the field but without that option)", err, m.typ, name)
			}
		}
	}
	return err
}

func zeroValue(k Kind) any {
	switch k {
	case Int64:
		return int64(0)
	case Uint64:
		return uint64(0)
	case Float64:
		return float64(0)
	case String:
		return ""
	case Bytes:
		return []byte{}
	}
	return false
}

// entry returns the values that v has in an index ("" = primary key), with the
// primary key at the end: that is its place among all the records.
func (m *model) entry(index string, v reflect.Value) ([]any, error) {
	var fields []KeyField
	if index != "" {
		i := slices.IndexFunc(m.def.Indexes, func(ix Index) bool { return ix.Name == index })
		if i < 0 {
			return nil, fmt.Errorf("%w: %v has no index %q", ErrNoIndex, m.typ, index)
		}
		fields = m.def.Indexes[i].Fields
	}
	fields = slices.Concat(fields, m.def.Key)
	vals := make([]any, len(fields))
	for i, k := range fields {
		f := &m.fields[m.byName[k.Name]]
		var err error
		if vals[i], err = f.encode(v.FieldByIndex(f.path)); err != nil {
			return nil, err
		}
	}
	return vals, nil
}

// stored returns a pointer to a copy of v as it would be read from the table:
// for example, with the times in microseconds. Otherwise, comparing it with
// records that have been read could give another order.
func (m *model) stored(v reflect.Value) (reflect.Value, error) {
	out := reflect.New(m.typ)
	for i := range m.fields {
		f := &m.fields[i]
		x, err := f.encode(v.FieldByIndex(f.path))
		if err != nil {
			return out, err
		}
		if err := f.decode(out.Elem().FieldByIndex(f.path), x); err != nil {
			return out, err
		}
	}
	return out, nil
}

// key returns the primary key of v.
func (m *model) key(v reflect.Value) ([]any, error) { return m.entry("", v) }

// replace replaces the record with the same key. The fields that T does not
// know keep their value, and so does a serial outside the key that is zero.
func (m *model) replace(t *Table, v reflect.Value) error {
	row, unknown, err := m.toRow(t, v)
	if err != nil {
		return err
	}
	field, keepSerial := m.serialField(v)
	if len(unknown) == 0 && !keepSerial {
		return t.Update(row...)
	}
	names := t.Columns()
	pk, err := m.key(v)
	if err != nil {
		return err
	}
	old, err := t.Get(pk...)
	if err != nil {
		return err
	}
	for _, i := range unknown {
		row[i] = old[i]
	}
	var serial int64
	if keepSerial {
		for i, name := range names {
			if name == m.fields[m.serial].name {
				row[i] = old[i]
				serial, _ = old[i].(int64)
			}
		}
	}
	if err := t.Update(row...); err != nil {
		return err
	}
	if keepSerial {
		field.SetInt(serial)
	}
	return nil
}

// write validates all the records and then applies f to each one within a
// single transaction. If the transaction is its own and it fails, it sets the
// serials that had been assigned back to zero.
func (s *Store[T]) write(recs []*T, f func(t *Table, v reflect.Value) error) error {
	for i, r := range recs {
		if r == nil {
			return fmt.Errorf("%w: record %d is nil", ErrBadRow, i)
		}
		if err := validate(r); err != nil {
			return err
		}
	}
	var assigned []reflect.Value
	err := s.run(s.db.Update, func(t *Table) error {
		for _, r := range recs {
			v := reflect.ValueOf(r).Elem()
			field, auto := s.m.serialField(v)
			if err := f(t, v); err != nil {
				return err
			}
			if auto {
				assigned = append(assigned, field)
			}
		}
		return nil
	})
	if err != nil && s.tx == nil {
		for _, field := range assigned {
			field.SetZero()
		}
	}
	return err
}

// Insert adds records, all of them or none if the transaction is its own. If
// they have a serial field set to zero, it writes the assigned number there. It
// returns ErrDuplicate if the primary key or a unique value is already there,
// and ErrNoRef if a ref field names a record that does not exist.
func (s *Store[T]) Insert(recs ...*T) error { return s.write(recs, s.m.insert) }

// Update replaces the records that have the same primary key. If any is not
// there, it returns ErrNotFound. It is not the Update of DB or of Tables, which
// opens a transaction: in shop.Update(func(s *Shop) error { return
// s.Clients.Update(&anna) }), the first one is the transaction and the second
// one replaces the record.
func (s *Store[T]) Update(recs ...*T) error { return s.write(recs, s.m.replace) }

// Modify calls f with the record that has this primary key and saves it as f
// leaves it, or returns ErrNotFound:
//
//	err := clients.Modify(func(c *Client) { c.City = "Olot" }, 7)
//
// Nobody can change the record between reading it and saving it, so no change
// of another goroutine is lost. f cannot change the primary key (ErrBadRow) or
// use the database.
func (s *Store[T]) Modify(f func(*T), key ...any) error {
	key, err := s.m.args("", key)
	if err != nil {
		return err
	}
	return s.run(s.db.Update, func(t *Table) error {
		row, err := t.Get(key...)
		if err != nil {
			return err
		}
		rec := new(T)
		if err := s.m.toStruct(t, row, reflect.ValueOf(rec).Elem()); err != nil {
			return err
		}
		return change(s.m, t, rec, f)
	})
}

// Upsert replaces the records that are already there and inserts the others.
func (s *Store[T]) Upsert(recs ...*T) error {
	return s.write(recs, func(t *Table, v reflect.Value) error {
		err := s.m.replace(t, v)
		if errors.Is(err, ErrNotFound) {
			err = s.m.insert(t, v)
		}
		return err
	})
}

// Delete deletes the record with this primary key, or returns ErrNotFound. If
// other records refer to it, it deletes them (ref=table:cascade) or returns
// ErrInUse (ref=table).
func (s *Store[T]) Delete(key ...any) error {
	key, err := s.m.args("", key)
	if err != nil {
		return err
	}
	return s.run(s.db.Update, func(t *Table) error { return t.Delete(key...) })
}

// Clear deletes all the records at once, without reading them, so it needs no
// memory however many there are. The table keeps its indexes and the numbering
// of its serial field. If a record of another table refers to one of them, it
// returns ErrInUse and deletes nothing, also with cascade: those have to be
// deleted first. To delete only some of them, use Query.Delete.
func (s *Store[T]) Clear() error {
	return s.run(s.db.Update, func(t *Table) error { return t.Clear() })
}

// Get returns the record with this primary key, or ErrNotFound.
func (s *Store[T]) Get(key ...any) (T, error) {
	var rec, zero T
	key, err := s.m.args("", key)
	if err != nil {
		return zero, err
	}
	err = s.run(s.db.viewStore, func(t *Table) error {
		row, err := t.Get(key...)
		if err != nil {
			return err
		}
		return s.m.toStruct(t, row, reflect.ValueOf(&rec).Elem())
	})
	if err != nil {
		return zero, err
	}
	return rec, nil
}

// Exists tells whether there is a record with this primary key, without reading
// it.
func (s *Store[T]) Exists(key ...any) (bool, error) {
	key, err := s.m.args("", key)
	if err != nil {
		return false, err
	}
	found := false
	err = s.run(s.db.viewStore, func(t *Table) error {
		c, err := t.Cursor("")
		if err != nil {
			return err
		}
		found = c.Seek(key...) && c.Matches(key...)
		return c.Err()
	})
	return found, err
}

// All walks all the records in primary key order. See Query.All.
func (s *Store[T]) All() iter.Seq2[T, error] { return s.By("").All() }

// By starts a query in the order of an index ("" = primary key).
func (s *Store[T]) By(index string) Query[T] { return Query[T]{s: s, index: index, limit: -1} }

// Where starts a query with the records that satisfy f, in primary key order.
// See Query.Where.
func (s *Store[T]) Where(f func(*T) bool) Query[T] { return s.By("").Where(f) }

// OrderBy starts a query with all the records sorted. See Query.OrderBy.
func (s *Store[T]) OrderBy(cmps ...func(a, b *T) int) Query[T] { return s.By("").OrderBy(cmps...) }

// Query is a query on an index. The methods that refine it return a copy of it,
// and nothing is read until All, Slice, First or Count is called:
//
//	for c, err := range clients.By("city").Eq("Girona").All() { ... }
//
// The limits accept only the first fields of the index, and then they include
// (or exclude) all the records that match them. They follow the order of the
// index: in a desc field, From is the largest value.
type Query[T any] struct {
	s        *Store[T]
	index    string
	from, to *bound
	after    *T // see AfterRecord
	where    []func(*T) bool
	order    []func(a, b *T) int
	reverse  bool
	limit    int
	read     *int            // if it is not nil, it counts the records that scan reads
	ctx      context.Context // see WithContext; nil = that of the transaction
}

type bound struct {
	vals []any
	open bool // the limit is left out
}

// Eq selects the records with these values.
func (q Query[T]) Eq(vals ...any) Query[T] { return q.From(vals...).To(vals...) }

// Prefix selects the records that have a string that begins like the last value
// of vals. The other values must be equal, as in Eq:
//
//	clients.By("name").Prefix("An")
//	clients.By("city_name").Prefix("Girona", "An")
func (q Query[T]) Prefix(vals ...any) Query[T] {
	if n := len(vals); n > 0 {
		vals = append(vals[:n-1:n-1], prefixOf{vals[n-1]})
	}
	return q.Eq(vals...)
}

// From selects the records from vals on, inclusive.
func (q Query[T]) From(vals ...any) Query[T] { q.from = &bound{vals, false}; return q }

// After selects the records after vals.
func (q Query[T]) After(vals ...any) Query[T] { q.from = &bound{vals, true}; return q }

// To selects the records up to vals, inclusive.
func (q Query[T]) To(vals ...any) Query[T] { q.to = &bound{vals, false}; return q }

// Before selects the records before vals.
func (q Query[T]) Before(vals ...any) Query[T] { q.to = &bound{vals, true}; return q }

// AfterRecord selects the records that come after rec in the order of the query,
// whatever it is: that of the index, that of OrderBy or that of Reverse. With
// Limit it gives the next page. A nil rec selects them all, which is the first
// page:
//
//	page, err := invoices.By("date").AfterRecord(last).Limit(20).Slice()
//
// Unlike After, it does not replace the limits of the query. Of rec, only the
// primary key and the fields that decide the order are used, and it does not
// matter whether it is still in the table. With an index it goes straight to
// its place; with OrderBy all the records have to be read for each page.
func (q Query[T]) AfterRecord(rec *T) Query[T] {
	q.after = nil
	if rec != nil {
		r := *rec // the caller could modify it
		q.after = &r
	}
	return q
}

// Where selects, among the records of the query, those that satisfy f. If it is
// called more than once, they must satisfy all of them.
//
// It works for any condition, also on fields without an index, but it reads all
// the records between the limits: if there are many, it is better to narrow
// them down first with an index. f must not modify the record or the database.
func (q Query[T]) Where(f func(*T) bool) Query[T] {
	q.where = append(q.where[:len(q.where):len(q.where)], f)
	return q
}

// OrderBy sorts the records with cmps, which are like the functions of
// slices.SortFunc. Each one breaks the ties of the previous one, and those that
// remain follow the order of the index. Asc and Desc make them from a field:
//
//	clients.OrderBy(
//		goisam.Desc(func(c *Client) int { return c.Age }),
//		goisam.Asc(func(c *Client) string { return c.Name }))
//
// It replaces any previous order. Before giving the first record it has to read
// them all and keep them in memory; with Limit(n), only about 2n. If there is
// an index with the required order, By has none of these costs.
func (q Query[T]) OrderBy(cmps ...func(a, b *T) int) Query[T] { q.order = cmps; return q }

// Asc compares two records by the value that key takes from them, from smallest
// to largest.
func Asc[T any, K cmp.Ordered](key func(*T) K) func(a, b *T) int {
	return func(a, b *T) int { return cmp.Compare(key(a), key(b)) }
}

// Desc compares two records by the value that key takes from them, from largest
// to smallest.
func Desc[T any, K cmp.Ordered](key func(*T) K) func(a, b *T) int {
	return func(a, b *T) int { return cmp.Compare(key(b), key(a)) }
}

// Reverse reverses the order of the results, whether it is that of the index or
// that of OrderBy. The limits From, To, etc. do not change.
func (q Query[T]) Reverse() Query[T] { q.reverse = !q.reverse; return q }

// WithContext makes the query stop, with ctx.Err(), when ctx ends. It is checked
// while the records are read, also in Count, Update and Delete. Without it, the
// query uses the context of the transaction of With, if it comes from
// UpdateContext or ViewContext:
//
//	list, err := clients.By("city").Eq("Vic").WithContext(r.Context()).Slice()
func (q Query[T]) WithContext(ctx context.Context) Query[T] { q.ctx = ctx; return q }

// context returns the context that applies to the query.
func (q Query[T]) context() context.Context {
	if q.ctx != nil {
		return q.ctx
	}
	if q.s.tx != nil && q.s.tx.ctx != nil {
		return q.s.tx.ctx
	}
	return context.Background()
}

// checkEvery is how many records are read between two looks at the context.
const checkEvery = 256

// Limit returns at most n records, the first ones after filtering and sorting.
func (q Query[T]) Limit(n int) Query[T] { q.limit = max(n, 0); return q }

// each calls f with the cursor on each record between the limits until it
// returns false. It does not look at Where, OrderBy or Limit.
func (q Query[T]) each(f func(t *Table, c *Cursor) (bool, error)) error {
	bounds := [2]*bound{q.from, q.to}
	for i, b := range bounds {
		if b != nil {
			vals, err := q.s.m.args(q.index, b.vals)
			if err != nil {
				return err
			}
			bounds[i] = &bound{vals, b.open}
		}
	}
	var after []any
	if q.after != nil && len(q.order) == 0 { // with OrderBy, scan does it
		var err error
		if after, err = q.s.m.entry(q.index, reflect.ValueOf(q.after).Elem()); err != nil {
			return err
		}
	}
	ctx := q.context()
	if err := ctx.Err(); err != nil {
		return err
	}
	return q.s.run(q.s.db.viewStore, func(t *Table) error {
		c, err := t.Cursor(q.index)
		if err != nil {
			return err
		}
		// In reverse it starts from the upper limit and everything is turned around.
		start, end, dir := bounds[0], bounds[1], 1
		edge, closed, open, next := c.First, c.Seek, c.SeekGT, c.Next
		if q.reverse {
			start, end, dir = end, start, -1
			edge, closed, open, next = c.Last, c.SeekLE, c.SeekLT, c.Prev
		}
		var ok bool
		if after != nil {
			if ok = open(after...); !ok {
				return c.Err()
			}
			if start != nil {
				d, err := c.Compare(start.vals...)
				if err != nil {
					return err
				}
				if d *= dir; d > 0 || d == 0 && !start.open {
					start = nil // it is already between the limits
				} else {
					after = nil
				}
			}
		}
		switch {
		case after != nil:
		case start == nil:
			ok = edge()
		case start.open:
			ok = open(start.vals...)
		default:
			ok = closed(start.vals...)
		}
		for n := 1; ok; n++ {
			if n%checkEvery == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			if end != nil {
				d, err := c.Compare(end.vals...)
				if err != nil {
					return err
				}
				if d *= dir; d > 0 || d == 0 && end.open {
					return nil
				}
			}
			if more, err := f(t, c); err != nil || !more {
				return err
			}
			ok = next()
		}
		return c.Err()
	})
}

// scan calls f with each record that satisfies Where, up to the limit or until
// f returns false. It does not look at OrderBy.
func (q Query[T]) scan(f func(*T) bool) error {
	if q.limit == 0 {
		return q.each(func(*Table, *Cursor) (bool, error) { return false, nil }) // only the errors
	}
	follows, err := q.follows()
	if err != nil {
		return err
	}
	n := 0
	return q.each(func(t *Table, c *Cursor) (bool, error) {
		row, err := c.Row()
		if err != nil {
			return false, err
		}
		if q.read != nil {
			*q.read++
		}
		rec := new(T)
		if err := q.s.m.toStruct(t, row, reflect.ValueOf(rec).Elem()); err != nil {
			return false, err
		}
		for _, ok := range q.where {
			if !ok(rec) {
				return true, nil
			}
		}
		if ok, err := follows(rec, c); err != nil || !ok {
			return err == nil, err
		}
		n++
		return f(rec) && n != q.limit, nil
	})
}

// compare compares two records by OrderBy. In reverse the walk is already
// backwards, and therefore so are the ties.
func (q Query[T]) compare(a, b *T) int {
	for _, f := range q.order {
		if d := f(a, b); d != 0 {
			if q.reverse {
				return -d
			}
			return d
		}
	}
	return 0
}

// follows returns a function that tells whether rec, where c is, goes after the
// record of AfterRecord in the order of OrderBy.
func (q Query[T]) follows() (func(rec *T, c *Cursor) (bool, error), error) {
	if q.after == nil || len(q.order) == 0 {
		return func(*T, *Cursor) (bool, error) { return true, nil }, nil
	}
	after, err := q.s.m.stored(reflect.ValueOf(q.after).Elem())
	if err != nil {
		return nil, err
	}
	last := after.Interface().(*T)
	entry, err := q.s.m.entry(q.index, after.Elem())
	return func(rec *T, c *Cursor) (bool, error) {
		if d := q.compare(rec, last); d != 0 {
			return d > 0, nil
		}
		d, err := c.Compare(entry...) // ties follow the order of the walk
		return d != 0 && d > 0 != q.reverse, err
	}, err
}

// sorted reads the records and returns them in the order of OrderBy.
func (q Query[T]) sorted() ([]*T, error) {
	var recs []*T
	limit := q.limit
	trim := func() {
		slices.SortStableFunc(recs, q.compare)
		if limit >= 0 && len(recs) > limit {
			clear(recs[limit:]) // so that they can be released
			recs = recs[:limit]
		}
	}
	if limit != 0 {
		q.limit = -1 // all of them have to be seen to know which are the first ones
	}
	err := q.scan(func(rec *T) bool {
		recs = append(recs, rec)
		// Those already beyond the limit are thrown away as it goes.
		if limit > 0 && len(recs) >= 64 && len(recs)/2 >= limit {
			trim()
		}
		return true
	})
	trim()
	return recs, err
}

// All walks the records of the query. If there is an error, it is given in the
// last iteration. Outside a transaction, the walk sees the data as it was at
// the start, and the Store can be modified inside the loop.
func (q Query[T]) All() iter.Seq2[T, error] {
	seq := q.all()
	if q.s.tx != nil {
		return seq
	}
	update := q.s.db.updateHere()
	return func(yield func(T, error) bool) {
		if q.s.db.stillIn(update) {
			var zero T
			yield(zero, ErrNeedWith)
			return
		}
		seq(yield)
	}
}

// all is All for whoever walks it right away, in the same goroutine.
func (q Query[T]) all() iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var err error
		if len(q.order) == 0 {
			err = q.scan(func(rec *T) bool { return yield(*rec, nil) })
		} else {
			var recs []*T
			if recs, err = q.sorted(); err == nil {
				for _, rec := range recs {
					if !yield(*rec, nil) {
						return
					}
				}
			}
		}
		if err != nil {
			var zero T
			yield(zero, err)
		}
	}
}

// Keys walks the entries of the index of the query without reading the
// records, which is faster: the values of the fields of the index followed by
// those of the primary key, as Cursor.Key gives them. In a field with :text,
// it is the simplified string:
//
//	for k, err := range clients.By("city").Keys() {
//		city, id := k[0].(string), k[1].(int64)
//		...
//	}
//
// It follows the limits, Reverse, Limit and AfterRecord. As Where and OrderBy
// need the records, with them it returns an error.
func (q Query[T]) Keys() iter.Seq2[[]any, error] {
	var update uint64
	if q.s.tx == nil {
		update = q.s.db.updateHere()
	}
	return func(yield func([]any, error) bool) {
		if q.s.db.stillIn(update) {
			yield(nil, ErrNeedWith)
			return
		}
		if len(q.where) > 0 || len(q.order) > 0 {
			yield(nil, errors.New("goisam: Keys cannot be used with Where or OrderBy, which need the records"))
			return
		}
		n, stopped := 0, false
		err := q.each(func(t *Table, c *Cursor) (bool, error) {
			if n == q.limit {
				return false, nil
			}
			key, err := c.Key()
			if err != nil {
				return false, err
			}
			n++
			if !yield(key, nil) {
				stopped = true
				return false, nil
			}
			return true, nil
		})
		if err != nil && !stopped {
			yield(nil, err)
		}
	}
}

// Slice returns all the records of the query.
func (q Query[T]) Slice() ([]T, error) {
	var out []T
	for rec, err := range q.all() {
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

// First returns the first record of the query, or ErrNotFound.
func (q Query[T]) First() (T, error) {
	if q.limit != 0 {
		q.limit = 1 // with OrderBy, so that the others need not be kept
	}
	for rec, err := range q.all() {
		return rec, err
	}
	var zero T
	return zero, ErrNotFound
}

// Count counts the records of the query. It only reads them if there is a
// Where, or an AfterRecord with OrderBy.
func (q Query[T]) Count() (int, error) {
	n := 0
	if len(q.where) > 0 || q.after != nil && len(q.order) > 0 {
		err := q.scan(func(*T) bool { n++; return true })
		return n, err
	}
	err := q.each(func(*Table, *Cursor) (bool, error) {
		if n == q.limit {
			return false, nil
		}
		n++
		return true, nil
	})
	return n, err
}

// Update calls f with each record of the query and saves it as f leaves it. It
// returns how many it has modified. It does everything in one transaction: if
// there is an error, it modifies none. (With With, those already modified are
// only undone if the function of the Update returns the error.)
//
//	clients.By("city").Eq("Girona").Update(func(c *Client) { c.Zone = 17 })
//
// First it selects the records and then it modifies them, so it repeats none
// even if f changes the fields of the index. f cannot change the primary key
// (ErrBadRow) or use the database.
//
// It modifies them in the order of the query, and a unique value cannot be
// repeated even for a moment: to add 1 to a unique field, start with the
// largest.
func (q Query[T]) Update(f func(*T)) (int, error) {
	return q.modify(func(t *Table, recs []*T) error {
		for _, rec := range recs {
			if err := change(q.s.m, t, rec, f); err != nil {
				return err
			}
		}
		return nil
	})
}

// change calls f with a record that has just been read and saves it.
func change[T any](m *model, t *Table, rec *T, f func(*T)) error {
	v := reflect.ValueOf(rec).Elem()
	before, err := m.key(v)
	if err != nil {
		return err
	}
	for i, k := range before {
		if b, ok := k.([]byte); ok {
			before[i] = bytes.Clone(b) // f could modify it
		}
	}
	f(rec)
	if err := validate(rec); err != nil {
		return err
	}
	after, err := m.key(v) // Validate could have changed it too
	if err != nil {
		return err
	}
	if !slices.EqualFunc(before, after, sameValue) {
		return fmt.Errorf("%w: the primary key cannot be changed (%v to %v)", ErrBadRow, before, after)
	}
	return m.replace(t, v)
}

// Delete deletes the records of the query and returns how many there were. It
// deletes all of them or none, also with With. They can refer to each other,
// but if any other record refers to them, it returns ErrInUse. It does not
// count those deleted in cascade.
func (q Query[T]) Delete() (int, error) {
	m := q.s.m
	return q.modify(func(t *Table, recs []*T) error {
		pks := make([][]any, len(recs))
		for i, rec := range recs {
			var err error
			if pks[i], err = m.key(reflect.ValueOf(rec).Elem()); err != nil {
				return err
			}
		}
		return t.DeleteAll(pks...)
	})
}

// modify calls f with the records of the query.
func (q Query[T]) modify(f func(t *Table, recs []*T) error) (int, error) {
	var recs []*T
	apply := func(tx *Tx) error {
		q.s = q.s.With(tx)
		t, err := tx.Table(q.s.m.def.Name)
		if err != nil {
			return err
		}
		if len(q.order) > 0 {
			recs, err = q.sorted()
		} else {
			err = q.scan(func(rec *T) bool { recs = append(recs, rec); return true })
		}
		if err != nil {
			return err
		}
		return f(t, recs)
	}
	var err error
	if q.s.tx != nil {
		err = apply(q.s.tx)
	} else {
		err = q.s.db.UpdateContext(q.context(), apply)
	}
	if err != nil {
		return 0, err
	}
	return len(recs), nil
}

// sameValue compares two values of a key. NaN is equal to NaN, as in the index.
func sameValue(a, b any) bool {
	switch x := a.(type) {
	case []byte:
		y, ok := b.([]byte)
		return ok && bytes.Equal(x, y)
	case float64:
		y, ok := b.(float64)
		return ok && cmp.Compare(x, y) == 0
	}
	return a == b
}
