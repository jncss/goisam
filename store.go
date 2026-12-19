package goisam

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
)

// Store és una taula vista com una col·lecció d'estructures T.
//
// Cada mètode s'executa en una transacció pròpia. Per fer diverses operacions
// en una de sola, dins d'un Update o un View cal fer servir With:
//
//	err := db.Update(func(tx *goisam.Tx) error {
//		clients := clients.With(tx)
//		...
//	})
//
// Dins d'un Update, un Store sense With retorna ErrNeedWith: escriure-hi
// s'esperaria a si mateix, i llegir-lo no veuria els canvis de la transacció.
// (Des d'una altra goroutine no es detecta.) OpenAll estalvia aquests With.
type Store[T any] struct {
	db *DB
	tx *Tx // nil = una transacció per operació
	m  *model
}

// Validator és una estructura que sap si es pot desar. Si T o *T ho és, Insert,
// Update, Upsert i Query.Update criden Validate abans de desar cada registre. Si
// retorna un error, no es desa, i l'error és també ErrInvalid.
//
// Amb un receptor punter, Validate també pot arreglar el registre, per exemple
// traient espais. Un camp serial encara val zero. No ha de fer servir la base de
// dades. En llegir no es crida.
//
// Si la signatura no és exactament aquesta, el mètode no es crida. Ho comprova el
// compilador amb:
//
//	var _ goisam.Validator = (*Client)(nil)
type Validator interface{ Validate() error }

// validate crida el Validate de rec, que és un *T, si en té.
func validate(rec any) error {
	if v, ok := rec.(Validator); ok {
		if err := v.Validate(); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}
	return nil
}

// OpenStore obre la taula name per desar-hi estructures T, i la crea si no
// existeix.
//
// Cada camp exportat de T és un camp de la taula. El tag goisam:"nom,opcions"
// en canvia el nom (per defecte, el de Go) i hi afegeix opcions; goisam:"-"
// l'ignora. Les opcions són:
//
//	key          forma part de la clau primària (com a mínim un camp)
//	serial       si val 0 en inserir, pren el número següent (int o int64)
//	index        té un índex
//	index=nom    forma part de l'índex nom, que pot tenir diversos camps
//	unique       com index, però sense valors repetits; també unique=nom
//	json         es desa com a JSON; serveix per a qualsevol tipus
//	ref=taula    ha de ser la clau primària d'un registre d'aquella taula; amb
//	             ref=taula:cascade, si s'esborra aquell també s'esborra aquest
//
// A key, index i unique s'hi pot afegir la posició dins la clau (si no, l'ordre
// és el de l'estructura) i :desc per a l'ordre descendent. Per exemple:
// index=ciutat_nom:2 o key:desc. Amb :text, l'índex d'un string no distingeix
// majúscules ni accents (vegeu Fold): index:text, unique:text, index=nom:2:text.
//
// S'admeten els enters, els reals, string, bool, []byte, time.Time i els tipus
// definits a partir d'aquests. Un punter a qualsevol d'ells admet nil (NULL).
// time.Time es desa amb precisió de microsegons i es llegeix en UTC. Un []byte
// nil es llegeix com a buit. Els camps de les estructures incrustades compten
// com si fossin de T.
//
// Si la taula ja existeix, s'adapta a T: s'hi afegeixen els camps nous (amb el
// valor zero als registres existents) i es creen, es refan o s'esborren índexs.
// Els camps de la taula que no són a T es conserven. Canviar la clau primària,
// el tipus d'un camp o si és punter dona ErrSchema.
func OpenStore[T any](db *DB, name string) (*Store[T], error) {
	m, err := newModel(name, reflect.TypeFor[T]())
	if err != nil {
		return nil, err
	}
	if err := db.Update(m.sync); err != nil {
		return nil, err
	}
	return &Store[T]{db: db, m: m}, nil
}

// With retorna el mateix Store lligat a una transacció.
func (s *Store[T]) With(tx *Tx) *Store[T] { return &Store[T]{db: s.db, tx: tx, m: s.m} }

func (s *Store[T]) run(own func(func(*Tx) error) error, f func(t *Table) error) error {
	g := func(tx *Tx) error {
		t, err := tx.Table(s.m.def.Name)
		if err != nil {
			return err
		}
		return f(t)
	}
	if s.tx != nil {
		return g(s.tx)
	}
	return own(g)
}

// columns diu quin camp de T és cada camp de la taula; -1 si no en té.
func (m *model) columns(t *Table) ([]int, error) {
	names := t.Columns()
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
		return nil, fmt.Errorf("%w: a la taula %q li falten camps de %v", ErrSchema, m.def.Name, m.typ)
	}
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

// toRow converteix una estructura en registre. Els camps que no són a T queden
// nil i se'n retornen les posicions.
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

// serialField retorna el camp serial de v si n'hi ha i encara val zero.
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
		return t.Insert(row...)
	}
	for i, name := range t.Columns() {
		if name == m.fields[m.serial].name {
			row[i] = nil
		}
	}
	id, err := t.InsertSerial(row...)
	if err != nil {
		return err
	}
	field.SetInt(id)
	return nil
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

// key retorna la clau primària de v.
func (m *model) key(v reflect.Value) ([]any, error) {
	pk := make([]any, len(m.def.Key))
	for i, k := range m.def.Key {
		f := &m.fields[m.byName[k.Name]]
		var err error
		if pk[i], err = f.encode(v.FieldByIndex(f.path)); err != nil {
			return nil, err
		}
	}
	return pk, nil
}

// replace substitueix el registre amb la mateixa clau. Els camps que T no
// coneix conserven el valor, i un serial de fora de la clau que valgui zero,
// també.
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

// write valida tots els registres i després aplica f a cadascun dins d'una sola
// transacció. Si la transacció és pròpia i falla, torna a posar a zero els serials
// que s'havien assignat.
func (s *Store[T]) write(recs []*T, f func(t *Table, v reflect.Value) error) error {
	for i, r := range recs {
		if r == nil {
			return fmt.Errorf("%w: el registre %d és nil", ErrRow, i)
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

// Insert afegeix registres, tots o cap si la transacció és pròpia. Si tenen un
// camp serial a zero, hi escriu el número assignat. Retorna ErrDuplicate si la
// clau primària o un valor unique ja hi són, i ErrNoRef si un camp ref diu un
// registre que no existeix.
func (s *Store[T]) Insert(recs ...*T) error { return s.write(recs, s.m.insert) }

// Update substitueix els registres que tenen la mateixa clau primària. Si algun
// no hi és, retorna ErrNotFound.
func (s *Store[T]) Update(recs ...*T) error { return s.write(recs, s.m.replace) }

// Upsert substitueix els registres que ja hi són i insereix els altres.
func (s *Store[T]) Upsert(recs ...*T) error {
	return s.write(recs, func(t *Table, v reflect.Value) error {
		err := s.m.replace(t, v)
		if errors.Is(err, ErrNotFound) {
			err = s.m.insert(t, v)
		}
		return err
	})
}

// Delete esborra el registre amb aquesta clau primària, o retorna ErrNotFound. Si
// altres registres hi fan referència, els esborra (ref=taula:cascade) o retorna
// ErrInUse (ref=taula).
func (s *Store[T]) Delete(key ...any) error {
	key, err := s.m.args("", key)
	if err != nil {
		return err
	}
	return s.run(s.db.Update, func(t *Table) error { return t.Delete(key...) })
}

// Get retorna el registre amb aquesta clau primària, o ErrNotFound.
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

// All recorre tots els registres per ordre de clau primària. Vegeu Query.All.
func (s *Store[T]) All() iter.Seq2[T, error] { return s.By("").All() }

// By comença una consulta en l'ordre d'un índex ("" = clau primària).
func (s *Store[T]) By(index string) Query[T] { return Query[T]{s: s, index: index, limit: -1} }

// Where comença una consulta amb els registres que compleixen f, en l'ordre de
// la clau primària. Vegeu Query.Where.
func (s *Store[T]) Where(f func(*T) bool) Query[T] { return s.By("").Where(f) }

// OrderBy comença una consulta amb tots els registres ordenats. Vegeu
// Query.OrderBy.
func (s *Store[T]) OrderBy(cmps ...func(a, b *T) int) Query[T] { return s.By("").OrderBy(cmps...) }

// Query és una consulta sobre un índex. Els mètodes que l'afinen en retornen una
// còpia, i no es llegeix res fins que es crida All, Slice, First o Count:
//
//	for c, err := range clients.By("ciutat").Eq("Girona").All() { ... }
//
// Els límits accepten només els primers camps de l'índex, i llavors inclouen (o
// exclouen) tots els registres que hi coincideixen. Segueixen l'ordre de
// l'índex: en un camp desc, From és el valor més gran.
type Query[T any] struct {
	s        *Store[T]
	index    string
	from, to *bound
	where    []func(*T) bool
	order    []func(a, b *T) int
	reverse  bool
	limit    int
}

type bound struct {
	vals []any
	open bool // el límit queda fora
}

// Eq tria els registres amb aquests valors.
func (q Query[T]) Eq(vals ...any) Query[T] { return q.From(vals...).To(vals...) }

// Prefix tria els registres que tenen un text que comença com l'últim valor de vals.
// Els altres valors han de ser iguals, com a Eq:
//
//	clients.By("nom").Prefix("An")
//	clients.By("ciutat_nom").Prefix("Girona", "An")
func (q Query[T]) Prefix(vals ...any) Query[T] {
	if n := len(vals); n > 0 {
		vals = append(vals[:n-1:n-1], prefixOf{vals[n-1]})
	}
	return q.Eq(vals...)
}

// From tria els registres a partir de vals, inclosos.
func (q Query[T]) From(vals ...any) Query[T] { q.from = &bound{vals, false}; return q }

// After tria els registres posteriors a vals.
func (q Query[T]) After(vals ...any) Query[T] { q.from = &bound{vals, true}; return q }

// To tria els registres fins a vals, inclosos.
func (q Query[T]) To(vals ...any) Query[T] { q.to = &bound{vals, false}; return q }

// Before tria els registres anteriors a vals.
func (q Query[T]) Before(vals ...any) Query[T] { q.to = &bound{vals, true}; return q }

// Where tria, d'entre els registres de la consulta, els que compleixen f. Si es
// crida més d'un cop, s'han de complir totes.
//
// Serveix per a qualsevol condició, també sobre camps sense índex, però llegeix
// tots els registres que hi ha entre els límits: si n'hi ha molts, convé acotar
// primer amb un índex. f no ha de modificar el registre ni la base de dades.
func (q Query[T]) Where(f func(*T) bool) Query[T] {
	q.where = append(q.where[:len(q.where):len(q.where)], f)
	return q
}

// OrderBy ordena els registres amb cmps, que són com les funcions de
// slices.SortFunc. Cada una desfà els empats de l'anterior, i els que queden
// segueixen l'ordre de l'índex. Asc i Desc en fan a partir d'un camp:
//
//	clients.OrderBy(
//		goisam.Desc(func(c *Client) int { return c.Edat }),
//		goisam.Asc(func(c *Client) string { return c.Nom }))
//
// Substitueix l'ordre que hi hagués. Abans de donar el primer registre els ha de
// llegir tots i tenir-los en memòria; amb Limit(n), només uns 2n. Si hi ha un
// índex amb l'ordre que cal, By no té cap d'aquests costos.
func (q Query[T]) OrderBy(cmps ...func(a, b *T) int) Query[T] { q.order = cmps; return q }

// Asc compara dos registres pel valor que en treu key, de petit a gran.
func Asc[T any, K cmp.Ordered](key func(*T) K) func(a, b *T) int {
	return func(a, b *T) int { return cmp.Compare(key(a), key(b)) }
}

// Desc compara dos registres pel valor que en treu key, de gran a petit.
func Desc[T any, K cmp.Ordered](key func(*T) K) func(a, b *T) int {
	return func(a, b *T) int { return cmp.Compare(key(b), key(a)) }
}

// Reverse inverteix l'ordre dels resultats, sigui el de l'índex o el d'OrderBy.
// Els límits From, To, etc. no canvien.
func (q Query[T]) Reverse() Query[T] { q.reverse = !q.reverse; return q }

// Limit retorna com a màxim n registres, els primers després de filtrar i
// ordenar.
func (q Query[T]) Limit(n int) Query[T] { q.limit = max(n, 0); return q }

// each crida f amb el cursor a cada registre entre els límits fins que retorna
// false. No mira Where, OrderBy ni Limit.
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
	return q.s.run(q.s.db.viewStore, func(t *Table) error {
		c, err := t.Cursor(q.index)
		if err != nil {
			return err
		}
		// En sentit invers es comença pel límit superior i tot es gira.
		start, end, dir := bounds[0], bounds[1], 1
		edge, closed, open, next := c.First, c.Seek, c.SeekGT, c.Next
		if q.reverse {
			start, end, dir = end, start, -1
			edge, closed, open, next = c.Last, c.SeekLE, c.SeekLT, c.Prev
		}
		var ok bool
		switch {
		case start == nil:
			ok = edge()
		case start.open:
			ok = open(start.vals...)
		default:
			ok = closed(start.vals...)
		}
		for ok {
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

// scan crida f amb cada registre que compleix Where, fins al límit o fins que f
// retorna false. No mira OrderBy.
func (q Query[T]) scan(f func(*T) bool) error {
	if q.limit == 0 {
		return q.each(func(*Table, *Cursor) (bool, error) { return false, nil }) // només els errors
	}
	n := 0
	return q.each(func(t *Table, c *Cursor) (bool, error) {
		row, err := c.Row()
		if err != nil {
			return false, err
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
		n++
		return f(rec) && n != q.limit, nil
	})
}

// sorted llegeix els registres i els retorna en l'ordre d'OrderBy.
func (q Query[T]) sorted() ([]*T, error) {
	// En sentit invers el recorregut ja és al revés, i per tant els empats també.
	compare := func(a, b *T) int {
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
	var recs []*T
	limit := q.limit
	trim := func() {
		slices.SortStableFunc(recs, compare)
		if limit >= 0 && len(recs) > limit {
			clear(recs[limit:]) // perquè es puguin alliberar
			recs = recs[:limit]
		}
	}
	if limit != 0 {
		q.limit = -1 // cal veure'ls tots per saber quins són els primers
	}
	err := q.scan(func(rec *T) bool {
		recs = append(recs, rec)
		// Els que ja queden fora del límit es van llençant.
		if limit > 0 && len(recs) >= 64 && len(recs)/2 >= limit {
			trim()
		}
		return true
	})
	trim()
	return recs, err
}

// All recorre els registres de la consulta. Si hi ha un error, el dona a l'última
// volta. Fora d'una transacció, el recorregut veu les dades tal com eren en
// començar, i dins del bucle es pot modificar el Store.
func (q Query[T]) All() iter.Seq2[T, error] {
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

// Slice retorna tots els registres de la consulta.
func (q Query[T]) Slice() ([]T, error) {
	var out []T
	for rec, err := range q.All() {
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

// First retorna el primer registre de la consulta, o ErrNotFound.
func (q Query[T]) First() (T, error) {
	if q.limit != 0 {
		q.limit = 1 // amb OrderBy, així no cal guardar els altres
	}
	for rec, err := range q.All() {
		return rec, err
	}
	var zero T
	return zero, ErrNotFound
}

// Count compta els registres de la consulta. Només els llegeix si hi ha Where.
func (q Query[T]) Count() (int, error) {
	n := 0
	if len(q.where) > 0 {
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

// Update crida f amb cada registre de la consulta i el desa tal com f el deixa.
// Retorna quants n'ha modificat. Ho fa tot en una transacció: si hi ha un error,
// no en modifica cap. (Amb With, els que ja havia modificat només es desfan si
// la funció de l'Update retorna l'error.)
//
//	clients.By("ciutat").Eq("Girona").Update(func(c *Client) { c.Zona = 17 })
//
// Primer tria els registres i després els modifica, o sigui que no en repeteix
// cap encara que f canviï els camps de l'índex. f no pot canviar la clau
// primària (ErrRow) ni fer servir la base de dades.
//
// Els modifica en l'ordre de la consulta, i un valor unique no pot estar repetit
// ni un moment: per sumar 1 a un camp unique cal començar pel més gran.
func (q Query[T]) Update(f func(*T)) (int, error) {
	m := q.s.m
	update := func(t *Table, rec *T) error {
		v := reflect.ValueOf(rec).Elem()
		before, err := m.key(v)
		if err != nil {
			return err
		}
		for i, k := range before {
			if b, ok := k.([]byte); ok {
				before[i] = bytes.Clone(b) // f el podria modificar
			}
		}
		f(rec)
		if err := validate(rec); err != nil {
			return err
		}
		after, err := m.key(v) // Validate també la podria haver canviat
		if err != nil {
			return err
		}
		if !slices.EqualFunc(before, after, sameValue) {
			return fmt.Errorf("%w: Update no pot canviar la clau primària (%v per %v)", ErrRow, before, after)
		}
		return m.replace(t, v)
	}
	return q.modify(func(t *Table, recs []*T) error {
		for _, rec := range recs {
			if err := update(t, rec); err != nil {
				return err
			}
		}
		return nil
	})
}

// Delete esborra els registres de la consulta i retorna quants n'hi havia. Com a
// Update, o els esborra tots o cap. Poden fer referència els uns als altres, però
// si n'hi fa algun altre registre, retorna ErrInUse. No compta els que s'esborren
// en cascada.
func (q Query[T]) Delete() (int, error) {
	m := q.s.m
	return q.modify(func(t *Table, recs []*T) error {
		for {
			var inUse []*T
			var last error
			for _, rec := range recs {
				pk, err := m.key(reflect.ValueOf(rec).Elem())
				if err == nil {
					err = t.Delete(pk...)
				}
				if errors.Is(err, ErrInUse) {
					inUse, last = append(inUse, rec), err
				} else if err != nil && !errors.Is(err, ErrNotFound) { // l'ha esborrat la cascada
					return err
				}
			}
			// Potser els que hi feien referència ja s'han esborrat. En una llista
			// de pares a fills, a l'inrevés surten tots a la segona volta.
			if len(inUse) == 0 || len(inUse) == len(recs) {
				return last
			}
			slices.Reverse(inUse)
			recs = inUse
		}
	})
}

// modify crida f amb els registres de la consulta.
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
		err = q.s.db.Update(apply)
	}
	if err != nil {
		return 0, err
	}
	return len(recs), nil
}

// sameValue compara dos valors d'una clau. NaN és igual a NaN, com a l'índex.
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
