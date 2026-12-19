package goisam

import (
	"strings"
	"testing"
)

type persona struct {
	ID   int64  `goisam:"id,key,serial"`
	Nom  string `goisam:"nom"`
	Cap  *int64 `goisam:"cap,index,ref=persones"`
	Dept string `goisam:"dept,index=dept_nom,ref=depts"`
}

type dept struct {
	Codi string `goisam:"codi,key"`
	Resp *int64 `goisam:"resp,unique,ref=persones"`
}

// empresa té referències en cercle, i la primera taula en necessita de posteriors.
type empresa struct {
	Tables[empresa]
	Persones *Store[persona] `goisam:"persones"`
	Depts    *Store[dept]    `goisam:"depts"`
}

func refsOf(t *testing.T, db *DB, name string) string {
	t.Helper()
	var out []string
	must(t, db.View(func(tx *Tx) error {
		for _, f := range must2(must2(tx.Table(name)).Def()).Fields {
			if f.Ref != "" {
				out = append(out, f.Name+">"+f.Ref)
			}
		}
		return nil
	}))
	return strings.Join(out, " ")
}

func TestRefs(t *testing.T) {
	db := emptyDB(t)
	e, err := OpenAll[empresa](db)
	must(t, err)
	if got := refsOf(t, db, "persones") + " " + refsOf(t, db, "depts"); got != "cap>persones dept>depts resp>persones" {
		t.Fatal(got)
	}
	before := db.Stats().TxID
	must2(OpenAll[empresa](db))
	if db.Stats().TxID != before {
		t.Fatal("tornar a obrir no ha d'escriure")
	}

	p := persona{Nom: "Anna", Dept: "X"}
	wantErr(t, e.Persones.Insert(&p), ErrNoRef)
	if p.ID != 0 {
		t.Fatal("no s'havia d'assignar cap número")
	}
	must(t, e.Depts.Insert(&dept{Codi: "X"}))
	must(t, e.Persones.Insert(&p))
	if p.ID != 1 {
		t.Fatal(p.ID)
	}
	q := persona{Nom: "Biel", Dept: "X", Cap: &p.ID}
	r := persona{Nom: "Carla", Dept: "X", Cap: &q.ID}
	must(t, e.Persones.Insert(&q, &r)) // r fa referència a q
	must(t, e.Depts.Update(&dept{Codi: "X", Resp: &r.ID}))

	wantErr(t, e.Persones.Delete(p.ID), ErrInUse)
	wantErr(t, e.Depts.Delete("X"), ErrInUse)
	no := int64(99)
	p.Cap = &no
	wantErr(t, e.Persones.Update(&p), ErrNoRef)
	p.Cap = &p.ID // ella mateixa
	must(t, e.Persones.Update(&p))

	// Totes es fan referència; n'hi ha una que també surt a depts.
	_, err = e.Persones.By("").Delete()
	wantErr(t, err, ErrInUse)
	if n, _ := e.Persones.By("").Count(); n != 3 {
		t.Fatal(n)
	}
	must(t, e.Depts.Update(&dept{Codi: "X"}))
	if n, err := e.Persones.By("").Delete(); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	must(t, e.Depts.Delete("X"))
	must(t, db.Check())
}

func TestDeleteLongChain(t *testing.T) {
	db := emptyDB(t)
	type node struct {
		ID   int64  `goisam:"id,key"`
		Pare *int64 `goisam:"pare,index,ref=nodes"`
	}
	s := store[node](t, db, "nodes")
	must(t, db.Update(func(tx *Tx) error {
		s := s.With(tx)
		for i := range int64(30000) {
			n := node{ID: i}
			if i > 0 {
				pare := i - 1
				n.Pare = &pare
			}
			must(t, s.Insert(&n))
		}
		return nil
	}))
	if n, err := s.By("").Delete(); n != 30000 || err != nil {
		t.Fatal(n, err)
	}
}

func TestRefTags(t *testing.T) {
	db := emptyDB(t)
	store[dept0](t, db, "depts")
	bad := func(want string, err error) {
		t.Helper()
		wantErr(t, err, ErrSchema)
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v, volia %q", err, want)
		}
	}
	_, err := OpenStore[struct {
		K int    `goisam:"k,key"`
		D string `goisam:"d,ref=depts"`
	}](db, "a")
	bad("afegeix-hi index", err)
	_, err = OpenStore[struct {
		K int    `goisam:"k,key"`
		D string `goisam:"d,index,ref"`
	}](db, "a")
	bad("ref=taula", err)
	_, err = OpenStore[struct {
		K int    `goisam:"k,key"`
		D string `goisam:"d,index,ref=depts:desc"`
	}](db, "a")
	bad("ref=taula", err)
	_, err = OpenStore[struct {
		K int    `goisam:"k,key"`
		D string `goisam:"d,index,ref=depts,ref=a"`
	}](db, "a")
	bad("més d'un ref", err)
	_, err = OpenStore[struct {
		K int    `goisam:"k,key"`
		D string `goisam:"d,index,ref=altres"`
	}](db, "a")
	bad("no existeix", err)
	_, err = OpenStore[struct {
		K int `goisam:"k,key"`
		D int `goisam:"d,index,ref=depts"`
	}](db, "a")
	bad("de tipus", err)
	must(t, db.View(func(tx *Tx) error {
		if names := must2(tx.Tables()); len(names) != 1 {
			t.Fatal(names)
		}
		return nil
	}))
}

type dept0 struct {
	Codi string `goisam:"codi,key"`
}

// TestRefMigration canvia el tag d'una taula amb dades.
func TestRefMigration(t *testing.T) {
	db := emptyDB(t)
	type v1 struct {
		ID int64  `goisam:"id,key"`
		D  string `goisam:"d"`
	}
	type v2 struct {
		ID int64  `goisam:"id,key"`
		D  string `goisam:"d,index,ref=depts"`
	}
	type v3 struct { // canvia l'índex que la referència necessita
		ID int64  `goisam:"id,key"`
		D  string `goisam:"d,unique,ref=depts"`
	}
	type v4 struct { // i ara, a una altra taula
		ID int64  `goisam:"id,key"`
		D  string `goisam:"d,unique,ref=altres"`
	}
	type parcial struct { // no coneix D
		ID int64 `goisam:"id,key"`
	}
	type nou struct {
		ID int64  `goisam:"id,key"`
		D  string `goisam:"d,index,ref=depts"`
		E  string `goisam:"e,index,ref=depts"`
	}
	type nouNil struct {
		ID int64   `goisam:"id,key"`
		D  string  `goisam:"d,index,ref=depts"`
		E  *string `goisam:"e,index,ref=depts"`
	}
	depts := store[dept0](t, db, "depts")
	store[dept0](t, db, "altres")
	old := store[v1](t, db, "t")
	must(t, old.Insert(&v1{1, "X"}))

	_, err := OpenStore[v2](db, "t")
	wantErr(t, err, ErrNoRef)
	must(t, old.Insert(&v1{2, "X"})) // no ha canviat res
	must(t, old.Delete(2))
	must(t, depts.Insert(&dept0{"X"}))

	check := func(want string) {
		t.Helper()
		if got := refsOf(t, db, "t"); got != want {
			t.Fatalf("%q, volia %q", got, want)
		}
		must(t, db.Check())
	}
	store[v2](t, db, "t")
	check("d>depts")
	store[parcial](t, db, "t")
	check("d>depts")
	store[v3](t, db, "t")
	check("d>depts")
	_, err = OpenStore[v4](db, "t")
	wantErr(t, err, ErrNoRef)
	must(t, store[dept0](t, db, "altres").Insert(&dept0{"X"}))
	store[v4](t, db, "t")
	check("d>altres")
	store[v1](t, db, "t")
	check("")
	_, err = OpenStore[nou](db, "t")
	wantErr(t, err, ErrNoRef) // "" no és cap dept
	store[nouNil](t, db, "t")
	check("d>depts e>depts")
}

func TestCascade(t *testing.T) {
	db := emptyDB(t)
	type Factura struct {
		ID     int64 `goisam:"id,key,serial"`
		Client int64 `goisam:"client,index,ref=clients"`
	}
	type Linia struct {
		Factura int64 `goisam:"factura,key:1,ref=factures:cascade"`
		Num     int   `goisam:"num,key:2"`
	}
	type Carpeta struct {
		ID   int64  `goisam:"id,key,serial"`
		Pare *int64 `goisam:"pare,index,ref=carpetes:cascade"`
	}
	type dades struct {
		Linies   *Store[Linia]   `goisam:"linies"`
		Factures *Store[Factura] `goisam:"factures"`
		Clients  *Store[client]  `goisam:"clients"`
		Carpetes *Store[Carpeta] `goisam:"carpetes"`
	}
	d, err := OpenAll[dades](db)
	must(t, err)
	before := db.Stats().TxID
	must2(OpenAll[dades](db))
	if db.Stats().TxID != before {
		t.Fatal("tornar a obrir no ha d'escriure")
	}
	c := client{Nom: "Anna"}
	must(t, d.Clients.Insert(&c))
	f, g := Factura{Client: c.ID}, Factura{Client: c.ID}
	must(t, d.Factures.Insert(&f, &g))
	must(t, d.Linies.Insert(&Linia{f.ID, 1}, &Linia{f.ID, 2}, &Linia{g.ID, 1}))
	wantErr(t, d.Clients.Delete(c.ID), ErrInUse)
	must(t, d.Factures.Delete(f.ID))
	if n := must2(d.Linies.By("").Count()); n != 1 {
		t.Fatal(n)
	}

	// Els que la consulta tria poden haver caigut ja amb els anteriors.
	a := Carpeta{}
	must(t, d.Carpetes.Insert(&a))
	b := Carpeta{Pare: &a.ID}
	must(t, d.Carpetes.Insert(&b, &Carpeta{Pare: &a.ID}))
	must(t, d.Carpetes.Insert(&Carpeta{Pare: &b.ID}))
	if n, err := d.Carpetes.By("").Delete(); n != 4 || err != nil {
		t.Fatal(n, err)
	}

	// Canviar només el cascade del tag.
	type Linia2 struct {
		Factura int64 `goisam:"factura,key:1,ref=factures"`
		Num     int   `goisam:"num,key:2"`
	}
	store[Linia2](t, db, "linies")
	wantErr(t, d.Factures.Delete(g.ID), ErrInUse)
	store[Linia](t, db, "linies")
	must(t, d.Factures.Delete(g.ID))
	must(t, d.Clients.Delete(c.ID))
	must(t, db.Check())
}
