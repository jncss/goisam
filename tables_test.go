package goisam

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

type invoice struct {
	ID     int64 `goisam:"id,key,serial"`
	Client int64 `goisam:"client,index"`
}

type entry struct {
	ID  int64  `goisam:"id,key,serial"`
	Who string `goisam:"who"`
}

type common struct {
	Log *Store[entry] `goisam:"log"`
}

type shop struct {
	Tables[shop]
	Clients  *Store[client] `goisam:"clients"`
	Invoices *Store[invoice]
	common
	Old  *Store[client] `goisam:"-"`
	Name string
}

func (b *shop) signUp(name string, fail error) (id int64, err error) {
	err = b.Update(func(b *shop) error {
		c := client{Name: name}
		if err := b.Clients.Insert(&c); err != nil {
			return err
		}
		id = c.ID
		if err := b.Invoices.Insert(&invoice{Client: c.ID}); err != nil {
			return err
		}
		return errors.Join(b.Log.Insert(&entry{Who: name}), fail)
	})
	return id, err
}

func (b *shop) counts(t *testing.T) string {
	t.Helper()
	var out string
	must(t, b.View(func(b *shop) error {
		out = fmt.Sprint(must2(b.Clients.By("").Count()), must2(b.Invoices.By("").Count()), must2(b.Log.By("").Count()))
		return nil
	}))
	return out
}

func TestOpenAll(t *testing.T) {
	db := emptyDB(t)
	b, err := OpenAll[shop](db)
	must(t, err)
	if b.Old != nil {
		t.Fatal("it should not be opened")
	}
	must(t, db.View(func(tx *Tx) error {
		names, err := tx.Tables()
		if got := strings.Join(names, " "); got != "Invoices clients log" {
			t.Fatal(got)
		}
		return err
	}))
	before := db.Stats().TxID
	must2(OpenAll[shop](db))
	if before != 1 || db.Stats().TxID != before {
		t.Fatalf("opening them made %d commits, and opening them again %d", before, db.Stats().TxID-before)
	}

	b.Name = "My own"
	must(t, b.Clients.Insert(&client{Name: "Anna"})) // outside a transaction
	must2(b.signUp("Biel", nil))
	if got := b.counts(t); got != "2 1 1" {
		t.Fatal(got)
	}
	boom := errors.New("boom")
	_, err = b.signUp("Carla", boom)
	wantErr(t, err, boom)
	if got := b.counts(t); got != "2 1 1" {
		t.Fatal(got)
	}
	var kept *shop
	must(t, b.Update(func(b2 *shop) error {
		kept = b2
		if b2 == b || b2.Name != "My own" {
			t.Fatal("it must be a copy with the other fields")
		}
		// A method that uses Update carries on in the same transaction.
		must2(b2.signUp("David", nil))
		if got := b2.counts(t); got != "3 2 2" {
			t.Fatal(got)
		}
		// With the one from outside it must be reported right away.
		_, err := b.signUp("Eva", nil)
		wantErr(t, err, ErrNeedWith)
		wantErr(t, b.View(func(*shop) error { return nil }), ErrNeedWith)
		return nil
	}))
	if got := b.counts(t); got != "3 2 2" {
		t.Fatal(got)
	}
	wantErr(t, b.Update(func(b *shop) error {
		must2(b.signUp("Eva", nil))
		return boom // it also undoes what signUp did
	}), boom)
	if got := b.counts(t); got != "3 2 2" {
		t.Fatal(got)
	}
	must(t, b.View(func(b *shop) error {
		_, err := b.signUp("Eva", nil)
		wantErr(t, err, ErrReadOnly)
		// Even if it does not get to write anything.
		wantErr(t, b.Update(func(*shop) error { return nil }), ErrReadOnly)
		return nil
	}))
	_, err = kept.signUp("late", nil)
	wantErr(t, err, ErrTxDone)
	must(t, db.Update(func(tx *Tx) error { _, err := b.With(tx).signUp("Eva", nil); return err }))
	if got := b.counts(t); got != "4 3 3" {
		t.Fatal(got)
	}
}

func TestOpenAllErrors(t *testing.T) {
	db := emptyDB(t)
	try := func(want string, _ any, err error) {
		t.Helper()
		if !errors.Is(err, ErrSchema) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	type dup struct {
		A *Store[client] `goisam:"x"`
		B *Store[client] `goisam:"x"`
	}
	type value struct{ A Store[client] }
	type private struct{ a *Store[client] }
	type opts struct {
		A *Store[client] `goisam:"x,key"`
	}
	type notStore struct {
		A *Store[client]
		B int `goisam:"b"`
	}
	type wrong struct {
		Tables[shop]
		A *Store[client]
	}
	type named struct {
		t Tables[named]
		A *Store[client]
	}
	type noKey struct{ A *Store[struct{ X int }] }
	a, err := OpenAll[dup](db)
	try("is repeated", a, err)
	b, err := OpenAll[value](db)
	try("must be a pointer", b, err)
	c, err := OpenAll[private](db)
	try("must be exported", c, err)
	d, err := OpenAll[opts](db)
	try("can only be the name", d, err)
	type badWas struct {
		A *Store[client] `goisam:"x,was="`
	}
	type repeatedWas struct {
		A *Store[client] `goisam:"x,was=y,was=y"`
	}
	type itselfWas struct {
		A *Store[client] `goisam:"x,was=x"`
	}
	d1, err := OpenAll[badWas](db)
	try("can only be the name", d1, err)
	d2, err := OpenAll[repeatedWas](db)
	try("is repeated", d2, err)
	d3, err := OpenAll[itselfWas](db)
	try("is repeated", d3, err)
	e, err := OpenAll[notStore](db)
	try("is not a *", e, err)
	f, err := OpenAll[wrong](db)
	try("Tables[wrong]", f, err)
	g, err := OpenAll[named](db)
	try("must be embedded", g, err)
	h, err := OpenAll[noKey](db)
	try("key", h, err)
	i, err := OpenAll[int](db)
	try("is not a struct", i, err)
	j, err := OpenAll[struct{}](db)
	try("has no", j, err)
	if db.Stats().TxID != 0 {
		t.Fatal("nothing should have been created")
	}

	// If one table does not match, none is created.
	store[struct {
		K string `goisam:"id,key"`
	}](t, db, "Invoices")
	k, err := OpenAll[shop](db)
	try("does not match", k, err)
	must(t, db.View(func(tx *Tx) error {
		if names := must2(tx.Tables()); len(names) != 1 {
			t.Fatal(names)
		}
		return nil
	}))
	defer func() {
		if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "OpenAll") {
			t.Fatal(r)
		}
	}()
	new(shop).Update(func(*shop) error { return nil })
}

type oldBill struct {
	ID       int64 `goisam:"id,key,serial"`
	Customer int64 `goisam:"customer,index,ref=customers"`
}

type newBill struct {
	ID       int64 `goisam:"id,key,serial"`
	Customer int64 `goisam:"customer,index,ref=clients"`
}

func TestOpenAllRenames(t *testing.T) {
	db := emptyDB(t)
	type before struct {
		Customers *Store[client]  `goisam:"customers"`
		Bills     *Store[oldBill] `goisam:"bills"`
	}
	type after struct {
		Clients  *Store[client]  `goisam:"clients,was=people,was=customers"`
		Invoices *Store[newBill] `goisam:"invoices,was=bills"`
	}
	b, err := OpenAll[before](db)
	must(t, err)
	anna := client{Name: "Anna"}
	must(t, b.Customers.Insert(&anna))
	must(t, b.Bills.Insert(&oldBill{Customer: anna.ID}))

	a, err := OpenAll[after](db)
	must(t, err)
	if c, err := a.Clients.Get(anna.ID); err != nil || c.Name != "Anna" {
		t.Fatal(c, err)
	}
	if n, err := a.Invoices.By("customer").Eq(anna.ID).Count(); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	wantErr(t, a.Clients.Delete(anna.ID), ErrInUse)
	wantErr(t, a.Invoices.Insert(&newBill{Customer: 99}), ErrNoRef)
	must(t, db.View(func(tx *Tx) error {
		if names := strings.Join(must2(tx.Tables()), " "); names != "clients invoices" {
			t.Fatal(names)
		}
		return nil
	}))

	// Once renamed, opening it again changes nothing.
	txid := db.Stats().TxID
	must2(OpenAll[after](db))
	if db.Stats().TxID != txid {
		t.Fatal("opening again must not write")
	}
	// If the old name comes back, the current table is the one used.
	must2(OpenAll[before](db))
	must2(OpenAll[after](db))
	if n, _ := a.Clients.By("").Count(); n != 1 {
		t.Fatal(n)
	}
	must(t, db.Check())
}

type agenda struct {
	Tables[agenda]
	ByCity   Query[client]  `goisam:"clients,index=city_name"` // before its table
	Clients  *Store[client] `goisam:"clients"`
	Invoices *Store[invoice]
	agendaQueries
	last  Query[client] // not exported and without a tag: it is of the program
	Mine  struct{ Query[client] }
	Other Query[client] `goisam:"-"`
}

type agendaQueries struct {
	ByClient Query[invoice] `goisam:"Invoices,index=client"`
}

func TestOpenAllQueries(t *testing.T) {
	db := emptyDB(t)
	b, err := OpenAll[agenda](db)
	must(t, err)
	must(t, b.Clients.Insert(&client{Name: "Anna", City: "Girona"}, &client{Name: "Pere", City: "Vic"},
		&client{Name: "Marta", City: "Girona"}))
	must(t, b.Invoices.Insert(&invoice{Client: 1}, &invoice{Client: 3}, &invoice{Client: 1}))

	names := func(q Query[client]) string {
		t.Helper()
		var out []string
		for _, c := range must2(q.Slice()) {
			out = append(out, c.Name)
		}
		return strings.Join(out, " ")
	}
	if got := names(b.ByCity.Eq("Girona")); got != "Anna Marta" {
		t.Fatal(got)
	}
	if got := names(b.ByCity.Reverse().Limit(1)); got != "Pere" {
		t.Fatal(got)
	}
	if got := names(b.ByCity); got != "Anna Marta Pere" { // the ones before have not changed it
		t.Fatal(got)
	}
	if p := must2(b.ByCity.Eq("Vic").Explain()); p.Index != "city_name" {
		t.Fatal(p)
	}
	if n := must2(b.ByClient.Eq(1).Count()); n != 2 {
		t.Fatal(n)
	}
	if b.last.s != nil || b.Mine.s != nil || b.Other.s != nil {
		t.Fatal("OpenAll must not touch them")
	}

	// Within a transaction they see what it has written, and are undone with it.
	fail := errors.New("no")
	err = b.Update(func(tx *agenda) error {
		must(t, tx.Clients.Insert(&client{Name: "Joan", City: "Vic"}))
		if got := names(tx.ByCity.Eq("Vic")); got != "Joan Pere" {
			t.Error(got)
		}
		if n := must2(tx.ByClient.Eq(1).Delete()); n != 2 {
			t.Error(n)
		}
		must(t, tx.View(func(tx *agenda) error {
			if n := must2(tx.ByClient.Count()); n != 1 {
				t.Error(n)
			}
			return nil
		}))
		// The ones from outside are not in it, as with a Store.
		if _, err := b.ByCity.Count(); !errors.Is(err, ErrNeedWith) {
			t.Error(err)
		}
		return fail
	})
	if err != fail {
		t.Fatal(err)
	}
	if got := names(b.ByCity.Eq("Vic")); got != "Pere" {
		t.Fatal(got)
	}
	if n := must2(b.ByClient.Count()); n != 3 {
		t.Fatal(n)
	}
	must(t, db.View(func(tx *Tx) error {
		if got := names(b.With(tx).ByCity.Eq("Vic")); got != "Pere" {
			t.Error(got)
		}
		return nil
	}))
}

func TestOpenAllQueryErrors(t *testing.T) {
	db := emptyDB(t)
	try := func(kind error, want string, _ any, err error) {
		t.Helper()
		if !errors.Is(err, kind) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	type noTag struct {
		Clients *Store[client] `goisam:"clients"`
		Q       Query[client]
	}
	type noIndex struct {
		Clients *Store[client] `goisam:"clients"`
		Q       Query[client]  `goisam:"clients"`
	}
	type emptyIndex struct {
		Clients *Store[client] `goisam:"clients"`
		Q       Query[client]  `goisam:"clients,index="`
	}
	type noTable struct {
		Clients *Store[client] `goisam:"clients"`
		Q       Query[client]  `goisam:"client,index=city_name"`
	}
	type otherType struct {
		Clients *Store[client] `goisam:"clients"`
		Q       Query[invoice] `goisam:"clients,index=city_name"`
	}
	type misspelt struct {
		Clients *Store[client] `goisam:"clients"`
		Q       Query[client]  `goisam:"clients,index=ctiy"`
	}
	type private struct {
		Clients *Store[client] `goisam:"clients"`
		q       Query[client]  `goisam:"clients,index=city_name"`
	}
	type pointer struct {
		Clients *Store[client] `goisam:"clients"`
		Q       *Query[client] `goisam:"clients,index=city_name"`
	}
	type AgendaQueries struct {
		ByClient Query[invoice] `goisam:"Invoices,index=client"`
	}
	type embedded struct {
		Invoices *Store[invoice]
		*AgendaQueries
	}
	const tag = "the table and the index"
	a, err := OpenAll[noTag](db)
	try(ErrSchema, tag, a, err)
	b, err := OpenAll[noIndex](db)
	try(ErrSchema, tag, b, err)
	c, err := OpenAll[emptyIndex](db)
	try(ErrSchema, tag, c, err)
	d, err := OpenAll[noTable](db)
	try(ErrSchema, `there is no table "client"`, d, err)
	e, err := OpenAll[otherType](db)
	try(ErrSchema, "are goisam.client", e, err)
	f, err := OpenAll[misspelt](db)
	try(ErrNoIndex, `misspelt.Q: goisam.client has no index "ctiy"`, f, err)
	g, err := OpenAll[private](db)
	try(ErrSchema, "must be exported", g, err)
	h, err := OpenAll[pointer](db)
	try(ErrSchema, "is not a *", h, err)
	i, err := OpenAll[embedded](db)
	try(ErrSchema, "without a pointer", i, err)
	if db.Stats().TxID != 0 {
		t.Fatal("nothing should have been created")
	}
}
