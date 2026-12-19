package goisam

import (
	"fmt"
	"reflect"
	"strings"
)

// Tables reuneix les taules d'un programa. S'incrusta en una estructura que té un
// camp *Store per cada taula, i OpenAll l'omple:
//
//	type Botiga struct {
//		goisam.Tables[Botiga]
//		Clients  *goisam.Store[Client]  `goisam:"clients"`
//		Factures *goisam.Store[Factura] `goisam:"factures"`
//	}
//
//	botiga, err := goisam.OpenAll[Botiga](db)
//	err = botiga.Clients.Insert(&anna) // una transacció per a ella sola
//
//	err = botiga.Update(func(b *Botiga) error {
//		// Tot el que es fa amb b és a la mateixa transacció.
//		if err := b.Clients.Update(&anna); err != nil {
//			return err
//		}
//		return b.Factures.Insert(&f)
//	})
//
// Dins d'una transacció, b.Update i b.View hi continuen, en lloc d'obrir-ne una
// altra. Així, un mètode de Botiga que faci servir Update tant es pot cridar sol
// com des d'un altre.
type Tables[T any] struct {
	self *T // l'estructura on és
	db   *DB
	tx   *Tx     // nil = fora de transacció
	path []int   // on és Tables dins de T
	all  [][]int // on són els Store
}

// tableStore és un *Store de qualsevol tipus. Els mètodes model i open es poden
// cridar amb un punter nil.
type tableStore interface {
	model(name string) (*model, error)
	open(db *DB, m *model) any
	bind(tx *Tx) any
}

func (*Store[T]) model(name string) (*model, error) { return newModel(name, reflect.TypeFor[T]()) }
func (*Store[T]) open(db *DB, m *model) any         { return &Store[T]{db: db, m: m} }
func (s *Store[T]) bind(tx *Tx) any                 { return s.With(tx) }

// isTables identifica qualsevol Tables.
type isTables interface{ tablesOf() reflect.Type }

func (*Tables[T]) tablesOf() reflect.Type { return reflect.TypeFor[T]() }

var tableStoreType = reflect.TypeFor[tableStore]()

// OpenAll obre totes les taules de T, que és una estructura com la de l'exemple de
// Tables, i crea o adapta les que calgui. Ho fa en una sola transacció: si una no
// es pot obrir, no en canvia cap.
//
// El tag diu el nom de la taula; si no n'hi ha, és el del camp, i amb "-" no
// s'obre. T també pot tenir altres camps, que OpenAll no toca. Dins d'una
// transacció es treballa amb una còpia de T: si hi ha un sync.Mutex o un camp que
// s'ha de veure des de fora, ha de ser un punter.
func OpenAll[T any](db *DB) (*T, error) {
	typ := reflect.TypeFor[T]()
	if typ.Kind() != reflect.Struct {
		return nil, fmt.Errorf("%w: %v no és una estructura", ErrSchema, typ)
	}
	out := new(T)
	var all [][]int
	var models []*model
	var tables *Tables[T]
	var tablesPath []int
	names := map[string]bool{}

	var walk func(t reflect.Type, path []int) error
	walk = func(t reflect.Type, path []int) error {
		for i := range t.NumField() {
			sf := t.Field(i)
			p := append(path[:len(path):len(path)], i)
			fail := func(format string, args ...any) error {
				return fmt.Errorf("%w: camp %v.%s: %s", ErrSchema, typ, sf.Name, fmt.Sprintf(format, args...))
			}
			ptr := reflect.PointerTo(sf.Type)
			tag, hasTag := sf.Tag.Lookup(tagName)
			switch {
			case tag == "-":
			case ptr.Implements(reflect.TypeFor[isTables]()):
				if !sf.IsExported() {
					return fail("s'ha d'incrustar")
				}
				field, ok := reflect.ValueOf(out).Elem().FieldByIndex(p).Addr().Interface().(*Tables[T])
				if !ok {
					return fail("ha de ser goisam.Tables[%s]", typ.Name())
				}
				tables, tablesPath = field, p
			case ptr.Implements(tableStoreType):
				return fail("ha de ser un punter: *goisam.Store")
			case sf.Type.Implements(tableStoreType):
				if !sf.IsExported() {
					return fail("ha de ser exportat")
				}
				if strings.Contains(tag, ",") {
					return fail("el tag d'una taula només pot ser el nom")
				}
				name := tag
				if name == "" {
					name = sf.Name
				}
				if names[name] {
					return fail("la taula %q està repetida", name)
				}
				names[name] = true
				m, err := reflect.Zero(sf.Type).Interface().(tableStore).model(name)
				if err != nil {
					return err
				}
				all, models = append(all, p), append(models, m)
			case hasTag:
				return fail("té tag però no és un *goisam.Store")
			case sf.Anonymous && hasStores(elem(sf.Type)) && sf.Type.Kind() == reflect.Pointer:
				return fail("una estructura amb taules s'ha d'incrustar sense punter")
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
		return nil, fmt.Errorf("%w: %v no té cap camp *goisam.Store", ErrSchema, typ)
	}
	err := db.Update(func(tx *Tx) error {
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

// hasStores diu si t és una estructura amb algun camp *Store.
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

// With retorna les taules lligades a una transacció, per fer-les servir dins d'un
// DB.Update o un DB.View. Amb Update i View d'aquí no cal.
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

// Update crida f amb les taules dins d'una transacció d'escriptura, com
// DB.Update: si f retorna un error, no es desa res.
//
// Si ja som dins d'una transacció, f hi continua. Llavors, si f falla, només es
// desfà el que ha fet si també s'acaba retornant l'error de la de fora.
func (g *Tables[T]) Update(f func(*T) error) error {
	self := g.opened()
	if g.tx == nil {
		return g.db.Update(func(tx *Tx) error { return f(g.With(tx)) })
	}
	if !g.tx.tx.Writable() {
		return ErrReadOnly
	}
	return f(self)
}

// View crida f amb les taules dins d'una transacció de lectura, com DB.View. Si ja
// som dins d'una transacció, f hi continua.
func (g *Tables[T]) View(f func(*T) error) error {
	self := g.opened()
	if g.tx == nil {
		return g.db.viewStore(func(tx *Tx) error { return f(g.With(tx)) })
	}
	return f(self)
}

func (g *Tables[T]) opened() *T {
	if g.self == nil {
		panic(fmt.Sprintf("goisam: %v s'ha d'obrir amb OpenAll", reflect.TypeFor[T]()))
	}
	return g.self
}
