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
