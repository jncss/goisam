package goisam

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Tables holds the tables of a program. It is embedded in a struct that has a
// *Store field for each table, and OpenAll fills it in:
//
//	type Shop struct {
//		goisam.Tables[Shop]
//		Clients  *goisam.Store[Client]  `goisam:"clients"`
//		Invoices *goisam.Store[Invoice] `goisam:"invoices"`
//	}
//
//	shop, err := goisam.OpenAll[Shop](db)
//	err = shop.Clients.Insert(&anna) // a transaction of its own
//
//	err = shop.Update(func(s *Shop) error {
//		// Everything done with s is in the same transaction.
//		if err := s.Clients.Update(&anna); err != nil { // replaces the record
//			return err
//		}
//		return s.Invoices.Insert(&inv)
//	})
//
// It can also have a Query field for each index, with the name of the table and
// that of the index in the tag. The compiler then checks the name of the field,
// and OpenAll that of the index, which with Store.By is not known to be wrong
// until the query is made:
//
//	ByClient goisam.Query[Invoice] `goisam:"invoices,index=client"`
//
//	n, err := shop.ByClient.Eq(7).Count() // shop.Invoices.By("client").Eq(7).Count()
//
// Within a transaction, s.Update and s.View carry on in it, instead of opening
// another one. That way, a method of Shop that uses Update can be called both
// on its own and from another one.
type Tables[T any] struct {
	self *T // the struct it is in
	db   *DB
	tx   *Tx     // nil = outside a transaction
	path []int   // where Tables is within T
	all  [][]int // where the Stores are
	qs   [][]int // where the queries are
}

// tableStore is a *Store of any type. The methods model and open can be called
// with a nil pointer.
type tableStore interface {
	model(name string) (*model, error)
	open(db *DB, m *model) any
	bind(tx *Tx) any
}

// tableQuery is a Query of any type. The method by can be called with an empty
// one: it is Store.By, or an empty Query and false if store is not of its type.
type tableQuery interface {
	by(store any, index string) (any, bool)
}

func (Query[T]) by(store any, index string) (any, bool) {
	s, ok := store.(*Store[T])
	if !ok {
		return Query[T]{}, false
	}
	return s.By(index), true
}

// bindTo changes the query itself: a new one in an interface would be an
// allocation of its whole size for each query in each transaction.
func (q *Query[T]) bindTo(tx *Tx) { q.s = q.s.With(tx) }

// queryField is a Query field of the struct of OpenAll.
type queryField struct {
	path         []int
	name         string
	table, index string
	fail         func(format string, args ...any) error
}

func (*Store[T]) model(name string) (*model, error) { return newModel(name, reflect.TypeFor[T]()) }
func (*Store[T]) open(db *DB, m *model) any         { return &Store[T]{db: db, m: m} }
func (s *Store[T]) bind(tx *Tx) any                 { return s.With(tx) }

// isTables identifies any Tables.
type isTables interface{ tablesOf() reflect.Type }

func (*Tables[T]) tablesOf() reflect.Type { return reflect.TypeFor[T]() }

var (
	tableStoreType = reflect.TypeFor[tableStore]()
	tableQueryType = reflect.TypeFor[tableQuery]()
)

// isQuery tells whether t is a Query, and not a struct that embeds one.
func isQuery(t reflect.Type) bool {
	if t.Kind() != reflect.Struct || !t.Implements(tableQueryType) {
		return false
	}
	q, _ := reflect.Zero(t).Interface().(tableQuery).by(nil, "")
	return reflect.TypeOf(q) == t
}

// OpenAll opens all the tables of T, which is a struct like the one in the
// example of Tables, and creates or adapts those that need it. It does so in a
// single transaction: if one cannot be opened, it changes none. If the file was
// opened with MustExist, a missing table is not created, and gives ErrNoTable.
//
// The tag gives the name of the table; without a tag, it is that of the field,
// and with "-" it is not opened. With goisam:"name,was=old", if the table is
// still called old, it is renamed first (see Tx.RenameTable); was can be
// repeated.
//
// The tag of a Query field is goisam:"table,index=name", and the table must be
// one of those of T. If it does not have that index, OpenAll gives ErrNoIndex.
//
// T can also have other fields, which OpenAll does not touch. Within a
// transaction a copy of T is used: if there is a sync.Mutex or a field that has
// to be seen from outside, it must be a pointer.
func OpenAll[T any](db *DB) (*T, error) {
	typ := reflect.TypeFor[T]()
	if typ.Kind() != reflect.Struct {
		return nil, fmt.Errorf("%w: %v is not a struct", ErrSchema, typ)
	}
	out := new(T)
	var all [][]int
	var models []*model
	var renames [][]string // the was of each model
	var queries []queryField
	var tables *Tables[T]
	var tablesPath []int
	names := map[string]bool{}

	var walk func(t reflect.Type, path []int) error
	walk = func(t reflect.Type, path []int) error {
		for i := range t.NumField() {
			sf := t.Field(i)
			p := append(path[:len(path):len(path)], i)
			fail := func(format string, args ...any) error {
				return fmt.Errorf("%w: field %v.%s: %s", ErrSchema, typ, sf.Name, fmt.Sprintf(format, args...))
			}
			ptr := reflect.PointerTo(sf.Type)
			tag, hasTag := sf.Tag.Lookup(tagName)
			switch {
			case tag == "-":
			case ptr.Implements(reflect.TypeFor[isTables]()):
				if !sf.IsExported() {
					return fail("it must be embedded")
				}
				field, ok := reflect.ValueOf(out).Elem().FieldByIndex(p).Addr().Interface().(*Tables[T])
				if !ok {
					return fail("it must be goisam.Tables[%s]", typ.Name())
				}
				tables, tablesPath = field, p
			case ptr.Implements(tableStoreType):
				return fail("it must be a pointer: *goisam.Store")
			case sf.Type.Implements(tableStoreType):
				if !sf.IsExported() {
					return fail("it must be exported")
				}
				name, opts, _ := strings.Cut(tag, ",")
				if name == "" {
					name = sf.Name
				}
				var was []string
				for _, opt := range strings.Split(opts, ",") {
					old, ok := strings.CutPrefix(opt, "was=")
					switch {
					case opts == "":
					case !ok || old == "":
						return fail("the tag of a table can only be the name and was=old, not %q", opt)
					case old == name || slices.Contains(was, old):
						return fail("was=%s is repeated", old)
					default:
						was = append(was, old)
					}
				}
				if names[name] {
					return fail("table %q is repeated", name)
				}
				names[name] = true
				m, err := reflect.Zero(sf.Type).Interface().(tableStore).model(name)
				if err != nil {
					return err
				}
				all, models, renames = append(all, p), append(models, m), append(renames, was)
			case isQuery(sf.Type) && (hasTag || sf.IsExported()):
				if !sf.IsExported() {
					return fail("it must be exported")
				}
				table, opt, _ := strings.Cut(tag, ",")
				index, ok := strings.CutPrefix(opt, "index=")
				if !ok || table == "" || index == "" {
					return fail("the tag of a query must be the table and the index: goisam:\"table,index=name\"")
				}
				queries = append(queries, queryField{p, sf.Name, table, index, fail})
			case hasTag:
				return fail("it has a tag but is not a *goisam.Store or a goisam.Query")
			case sf.Anonymous && hasStores(elem(sf.Type)) && sf.Type.Kind() == reflect.Pointer:
				return fail("a struct with tables must be embedded without a pointer")
			case sf.Anonymous && sf.Type.Kind() == reflect.Struct:
				if err := walk(sf.Type, p); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(typ, nil); err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("%w: %v has no *goisam.Store field", ErrSchema, typ)
	}
	of := make([]int, len(queries)) // the table of each query
	for i, q := range queries {
		of[i] = slices.IndexFunc(models, func(m *model) bool { return m.def.Name == q.table })
		if of[i] < 0 {
			return nil, q.fail("there is no table %q in %v", q.table, typ)
		}
		m := models[of[i]]
		store := reflect.Zero(typ.FieldByIndex(all[of[i]]).Type).Interface()
		if _, ok := reflect.Zero(typ.FieldByIndex(q.path).Type).Interface().(tableQuery).by(store, ""); !ok {
			return nil, q.fail("the records of the table %q are %v", q.table, m.typ)
		}
		if !slices.ContainsFunc(m.def.Indexes, func(ix Index) bool { return ix.Name == q.index }) {
			return nil, fmt.Errorf("%w: field %v.%s: %v has no index %q", ErrNoIndex, typ, q.name, m.typ, q.index)
		}
	}
	err := db.syncTables(func(tx *Tx) error {
		have, err := tx.Tables()
		if err != nil {
			return err
		}
		for i, m := range models {
			if slices.Contains(have, m.def.Name) {
				continue
			}
			if j := slices.IndexFunc(renames[i], func(old string) bool { return slices.Contains(have, old) }); j >= 0 {
				if err := tx.RenameTable(renames[i][j], m.def.Name); err != nil {
					return err
				}
				if have, err = tx.Tables(); err != nil {
					return err
				}
			}
		}
		if err := tx.mustHave(models...); err != nil {
			return err
		}
		for _, m := range models {
			if err := m.syncTable(tx); err != nil {
				return err
			}
		}
		for _, m := range models {
			if err := m.syncRefs(tx); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	v := reflect.ValueOf(out).Elem()
	for i, p := range all {
		f := v.FieldByIndex(p)
		f.Set(reflect.ValueOf(f.Interface().(tableStore).open(db, models[i])))
	}
	for i, q := range queries {
		f := v.FieldByIndex(q.path)
		query, _ := f.Interface().(tableQuery).by(v.FieldByIndex(all[of[i]]).Interface(), q.index)
		f.Set(reflect.ValueOf(query))
	}
	if tables != nil {
		*tables = Tables[T]{self: out, db: db, path: tablesPath, all: all}
		for _, q := range queries {
			tables.qs = append(tables.qs, q.path)
		}
	}
	return out, nil
}

// hasStores tells whether t is a struct with some *Store field, or some Query
// with a tag.
func hasStores(t reflect.Type) bool {
	if t.Kind() != reflect.Struct {
		return false
	}
	for i := range t.NumField() {
		_, hasTag := t.Field(i).Tag.Lookup(tagName)
		if typ := t.Field(i).Type; typ.Implements(tableStoreType) || hasTag && isQuery(typ) {
			return true
		}
	}
	return false
}

// With returns the tables bound to a transaction, to use them within a
// DB.Update or a DB.View. With the Update and View from here it is not needed.
func (g *Tables[T]) With(tx *Tx) *T {
	out := new(T)
	*out = *g.opened()
	v := reflect.ValueOf(out).Elem()
	for _, p := range g.all {
		f := v.FieldByIndex(p)
		f.Set(reflect.ValueOf(f.Interface().(tableStore).bind(tx)))
	}
	for _, p := range g.qs {
		v.FieldByIndex(p).Addr().Interface().(interface{ bindTo(*Tx) }).bindTo(tx)
	}
	*v.FieldByIndex(g.path).Addr().Interface().(*Tables[T]) = Tables[T]{self: out, db: g.db, tx: tx, path: g.path, all: g.all, qs: g.qs}
	return out
}

// Update calls f with the tables within a write transaction, like DB.Update: if
// f returns an error, nothing is saved.
//
// If we are already within a transaction, f carries on in it. Then, if f fails,
// what it did is only undone if the error of the outer one ends up being
// returned too.
func (g *Tables[T]) Update(f func(*T) error) error {
	return g.UpdateContext(context.Background(), f)
}

// UpdateContext is Update with a context, like DB.UpdateContext. Within a
// transaction, the one that applies is that of the transaction.
func (g *Tables[T]) UpdateContext(ctx context.Context, f func(*T) error) error {
	self := g.opened()
	if g.tx == nil {
		return g.db.UpdateContext(ctx, func(tx *Tx) error { return f(g.With(tx)) })
	}
	if !g.tx.tx.Writable() {
		return ErrReadOnly
	}
	return f(self)
}

// View calls f with the tables within a read transaction, like DB.View. If we
// are already within a transaction, f carries on in it.
func (g *Tables[T]) View(f func(*T) error) error {
	return g.ViewContext(context.Background(), f)
}

// ViewContext is View with a context, like DB.ViewContext. Within a
// transaction, the one that applies is that of the transaction.
func (g *Tables[T]) ViewContext(ctx context.Context, f func(*T) error) error {
	self := g.opened()
	if g.tx == nil {
		if g.db.insideUpdate() {
			return ErrNeedWith
		}
		return g.db.ViewContext(ctx, func(tx *Tx) error { return f(g.With(tx)) })
	}
	return f(self)
}

func (g *Tables[T]) opened() *T {
	if g.self == nil {
		panic(fmt.Sprintf("goisam: %v must be opened with OpenAll", reflect.TypeFor[T]()))
	}
	return g.self
}
