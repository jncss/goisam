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
// Within a transaction, s.Update and s.View carry on in it, instead of opening
// another one. That way, a method of Shop that uses Update can be called both
// on its own and from another one.
type Tables[T any] struct {
	self *T // the struct it is in
	db   *DB
	tx   *Tx     // nil = outside a transaction
	path []int   // where Tables is within T
	all  [][]int // where the Stores are
}

// tableStore is a *Store of any type. The methods model and open can be called
// with a nil pointer.
type tableStore interface {
	model(name string) (*model, error)
	open(db *DB, m *model) any
	bind(tx *Tx) any
}

func (*Store[T]) model(name string) (*model, error) { return newModel(name, reflect.TypeFor[T]()) }
func (*Store[T]) open(db *DB, m *model) any         { return &Store[T]{db: db, m: m} }
func (s *Store[T]) bind(tx *Tx) any                 { return s.With(tx) }

// isTables identifies any Tables.
type isTables interface{ tablesOf() reflect.Type }

func (*Tables[T]) tablesOf() reflect.Type { return reflect.TypeFor[T]() }

var tableStoreType = reflect.TypeFor[tableStore]()

// OpenAll opens all the tables of T, which is a struct like the one in the
// example of Tables, and creates or adapts those that need it. It does so in a
// single transaction: if one cannot be opened, it changes none. If the file was
// opened with MustExist, a missing table is not created, and gives ErrNoTable.
//
// The tag gives the name of the table; without a tag, it is that of the field,
// and with "-" it is not opened. With goisam:"name,was=old", if the table is
// still called old, it is renamed first (see Tx.RenameTable); was can be
// repeated. T can also have other fields, which OpenAll
// does not touch. Within a transaction a copy of T is used: if there is a
// sync.Mutex or a field that has to be seen from outside, it must be a pointer.
func OpenAll[T any](db *DB) (*T, error) {
	typ := reflect.TypeFor[T]()
	if typ.Kind() != reflect.Struct {
		return nil, fmt.Errorf("%w: %v is not a struct", ErrSchema, typ)
	}
	out := new(T)
	var all [][]int
	var models []*model
	var renames [][]string // the was of each model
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
			case hasTag:
				return fail("it has a tag but is not a *goisam.Store")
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
	if tables != nil {
		*tables = Tables[T]{self: out, db: db, path: tablesPath, all: all}
	}
	return out, nil
}

// hasStores tells whether t is a struct with some *Store field.
func hasStores(t reflect.Type) bool {
	if t.Kind() != reflect.Struct {
		return false
	}
	for i := range t.NumField() {
		if t.Field(i).Type.Implements(tableStoreType) {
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
	*v.FieldByIndex(g.path).Addr().Interface().(*Tables[T]) = Tables[T]{self: out, db: g.db, tx: tx, path: g.path, all: g.all}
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
