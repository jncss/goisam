package goisam

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

type factura struct {
	ID     int64 `goisam:"id,key,serial"`
	Client int64 `goisam:"client,index"`
}

type apunt struct {
	ID  int64  `goisam:"id,key,serial"`
	Qui string `goisam:"qui"`
}

type comuns struct {
	Registre *Store[apunt] `goisam:"registre"`
}

type botiga struct {
	Tables[botiga]
	Clients  *Store[client] `goisam:"clients"`
	Factures *Store[factura]
	comuns
	Antiga *Store[client] `goisam:"-"`
	Nom    string
}

func (b *botiga) alta(nom string, fail error) (id int64, err error) {
	err = b.Update(func(b *botiga) error {
		c := client{Nom: nom}
		if err := b.Clients.Insert(&c); err != nil {
			return err
		}
		id = c.ID
		if err := b.Factures.Insert(&factura{Client: c.ID}); err != nil {
			return err
		}
		return errors.Join(b.Registre.Insert(&apunt{Qui: nom}), fail)
	})
	return id, err
}

func (b *botiga) counts(t *testing.T) string {
	t.Helper()
	var out string
	must(t, b.View(func(b *botiga) error {
		out = fmt.Sprint(must2(b.Clients.By("").Count()), must2(b.Factures.By("").Count()), must2(b.Registre.By("").Count()))
		return nil
	}))
	return out
}

func TestOpenAll(t *testing.T) {
	db := emptyDB(t)
	b, err := OpenAll[botiga](db)
	must(t, err)
	if b.Antiga != nil {
		t.Fatal("no s'havia d'obrir")
	}
	must(t, db.View(func(tx *Tx) error {
		names, err := tx.Tables()
		if got := strings.Join(names, " "); got != "Factures clients registre" {
			t.Fatal(got)
		}
		return err
	}))
	before := db.Stats().TxID
	must2(OpenAll[botiga](db))
	if before != 1 || db.Stats().TxID != before {
		t.Fatalf("obrir-les ha fet %d commits, i tornar-hi %d", before, db.Stats().TxID-before)
	}

	b.Nom = "La meva"
	must(t, b.Clients.Insert(&client{Nom: "Anna"})) // fora de transacció
	must2(b.alta("Biel", nil))
	if got := b.counts(t); got != "2 1 1" {
		t.Fatal(got)
	}
	boom := errors.New("pum")
	_, err = b.alta("Carla", boom)
	wantErr(t, err, boom)
	if got := b.counts(t); got != "2 1 1" {
		t.Fatal(got)
	}
	var kept *botiga
	must(t, b.Update(func(b2 *botiga) error {
		kept = b2
		if b2 == b || b2.Nom != "La meva" {
			t.Fatal("ha de ser una còpia amb els altres camps")
		}
		// Un mètode que fa servir Update continua la mateixa transacció.
		must2(b2.alta("David", nil))
		if got := b2.counts(t); got != "3 2 2" {
			t.Fatal(got)
		}
		// Amb la de fora s'ha d'avisar de seguida.
		_, err := b.alta("Eva", nil)
		wantErr(t, err, ErrNeedWith)
		wantErr(t, b.View(func(*botiga) error { return nil }), ErrNeedWith)
		return nil
	}))
	if got := b.counts(t); got != "3 2 2" {
		t.Fatal(got)
	}
	wantErr(t, b.Update(func(b *botiga) error {
		must2(b.alta("Eva", nil))
		return boom // també desfà el que ha fet alta
	}), boom)
	if got := b.counts(t); got != "3 2 2" {
		t.Fatal(got)
	}
	must(t, b.View(func(b *botiga) error {
		_, err := b.alta("Eva", nil)
		wantErr(t, err, ErrReadOnly)
		// Encara que no arribi a escriure res.
		wantErr(t, b.Update(func(*botiga) error { return nil }), ErrReadOnly)
		return nil
	}))
	_, err = kept.alta("tard", nil)
	wantErr(t, err, ErrTxDone)
	must(t, db.Update(func(tx *Tx) error { _, err := b.With(tx).alta("Eva", nil); return err }))
	if got := b.counts(t); got != "4 3 3" {
		t.Fatal(got)
	}
}

func TestOpenAllErrors(t *testing.T) {
	db := emptyDB(t)
	try := func(want string, _ any, err error) {
		t.Helper()
		if !errors.Is(err, ErrSchema) || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, volia %q", err, want)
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
		Tables[botiga]
		A *Store[client]
	}
	type named struct {
		t Tables[named]
		A *Store[client]
	}
	type sense struct{ A *Store[struct{ X int }] }
	a, err := OpenAll[dup](db)
	try("repetida", a, err)
	b, err := OpenAll[value](db)
	try("punter", b, err)
	c, err := OpenAll[private](db)
	try("exportat", c, err)
	d, err := OpenAll[opts](db)
	try("només pot ser el nom", d, err)
	e, err := OpenAll[notStore](db)
	try("no és un", e, err)
	f, err := OpenAll[wrong](db)
	try("Tables[wrong]", f, err)
	g, err := OpenAll[named](db)
	try("incrustar", g, err)
	h, err := OpenAll[sense](db)
	try("key", h, err)
	i, err := OpenAll[int](db)
	try("no és una estructura", i, err)
	j, err := OpenAll[struct{}](db)
	try("cap camp", j, err)
	if db.Stats().TxID != 0 {
		t.Fatal("no s'havia de crear res")
	}

	// Si una taula no encaixa, no se'n crea cap.
	store[struct {
		K string `goisam:"id,key"`
	}](t, db, "Factures")
	k, err := OpenAll[botiga](db)
	try("no encaixa", k, err)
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
	new(botiga).Update(func(*botiga) error { return nil })
}
