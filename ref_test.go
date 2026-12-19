package goisam

import (
	"strings"
	"testing"
)

type person struct {
	ID   int64  `goisam:"id,key,serial"`
	Name string `goisam:"name"`
	Boss *int64 `goisam:"boss,index,ref=people"`
	Dept string `goisam:"dept,index=dept_name,ref=depts"`
}

type dept struct {
	Code string `goisam:"code,key"`
	Lead *int64 `goisam:"lead,unique,ref=people"`
}

// company has circular references, and its first table needs later ones.
type company struct {
	Tables[company]
	People *Store[person] `goisam:"people"`
	Depts  *Store[dept]   `goisam:"depts"`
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
	e, err := OpenAll[company](db)
	must(t, err)
	if got := refsOf(t, db, "people") + " " + refsOf(t, db, "depts"); got != "boss>people dept>depts lead>people" {
		t.Fatal(got)
	}
	before := db.Stats().TxID
	must2(OpenAll[company](db))
	if db.Stats().TxID != before {
		t.Fatal("opening again must not write")
	}

	p := person{Name: "Anna", Dept: "X"}
	wantErr(t, e.People.Insert(&p), ErrNoRef)
	if p.ID != 0 {
		t.Fatal("no number should have been assigned")
	}
	must(t, e.Depts.Insert(&dept{Code: "X"}))
	must(t, e.People.Insert(&p))
	if p.ID != 1 {
		t.Fatal(p.ID)
	}
	q := person{Name: "Biel", Dept: "X", Boss: &p.ID}
	r := person{Name: "Carla", Dept: "X", Boss: &q.ID}
	must(t, e.People.Insert(&q, &r)) // r refers to q
	must(t, e.Depts.Update(&dept{Code: "X", Lead: &r.ID}))

	wantErr(t, e.People.Delete(p.ID), ErrInUse)
	wantErr(t, e.Depts.Delete("X"), ErrInUse)
	no := int64(99)
	p.Boss = &no
	wantErr(t, e.People.Update(&p), ErrNoRef)
	p.Boss = &p.ID // itself
	must(t, e.People.Update(&p))

	// They all refer to it; there is one that also shows up in depts.
	_, err = e.People.By("").Delete()
	wantErr(t, err, ErrInUse)
	if n, _ := e.People.By("").Count(); n != 3 {
		t.Fatal(n)
	}
	must(t, e.Depts.Update(&dept{Code: "X"}))
	if n, err := e.People.By("").Delete(); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	must(t, e.Depts.Delete("X"))
	must(t, db.Check())
}

func TestDeleteLongChain(t *testing.T) {
	db := emptyDB(t)
	type node struct {
		ID     int64  `goisam:"id,key"`
		Parent *int64 `goisam:"parent,index,ref=nodes"`
	}
	s := store[node](t, db, "nodes")
	must(t, db.Update(func(tx *Tx) error {
		s := s.With(tx)
		for i := range int64(30000) {
			n := node{ID: i}
			if i > 0 {
				parent := i - 1
				n.Parent = &parent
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
			t.Errorf("%v, want %q", err, want)
		}
	}
	_, err := OpenStore[struct {
		K int    `goisam:"k,key"`
		D string `goisam:"d,ref=depts"`
	}](db, "a")
	bad("add index to it", err)
	_, err = OpenStore[struct {
		K int    `goisam:"k,key"`
		D string `goisam:"d,index,ref"`
	}](db, "a")
	bad("ref=table", err)
	_, err = OpenStore[struct {
		K int    `goisam:"k,key"`
		D string `goisam:"d,index,ref=depts:desc"`
	}](db, "a")
	bad("ref=table", err)
	_, err = OpenStore[struct {
		K int    `goisam:"k,key"`
		D string `goisam:"d,index,ref=depts,ref=a"`
	}](db, "a")
	bad("more than one ref", err)
	_, err = OpenStore[struct {
		K int    `goisam:"k,key"`
		D string `goisam:"d,index,ref=others"`
	}](db, "a")
	bad("does not exist", err)
	_, err = OpenStore[struct {
		K int `goisam:"k,key"`
		D int `goisam:"d,index,ref=depts"`
	}](db, "a")
	bad("of type", err)
	must(t, db.View(func(tx *Tx) error {
		if names := must2(tx.Tables()); len(names) != 1 {
			t.Fatal(names)
		}
		return nil
	}))
}

type dept0 struct {
	Code string `goisam:"code,key"`
}

// TestRefMigration changes the tag of a table with data.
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
	type v3 struct { // changes the index that the reference needs
		ID int64  `goisam:"id,key"`
		D  string `goisam:"d,unique,ref=depts"`
	}
	type v4 struct { // and now, to another table
		ID int64  `goisam:"id,key"`
		D  string `goisam:"d,unique,ref=others"`
	}
	type partial struct { // it does not know D
		ID int64 `goisam:"id,key"`
	}
	type newer struct {
		ID int64  `goisam:"id,key"`
		D  string `goisam:"d,index,ref=depts"`
		E  string `goisam:"e,index,ref=depts"`
	}
	type newerNil struct {
		ID int64   `goisam:"id,key"`
		D  string  `goisam:"d,index,ref=depts"`
		E  *string `goisam:"e,index,ref=depts"`
	}
	depts := store[dept0](t, db, "depts")
	store[dept0](t, db, "others")
	old := store[v1](t, db, "t")
	must(t, old.Insert(&v1{1, "X"}))

	_, err := OpenStore[v2](db, "t")
	wantErr(t, err, ErrNoRef)
	must(t, old.Insert(&v1{2, "X"})) // nothing has changed
	must(t, old.Delete(2))
	must(t, depts.Insert(&dept0{"X"}))

	check := func(want string) {
		t.Helper()
		if got := refsOf(t, db, "t"); got != want {
			t.Fatalf("%q, want %q", got, want)
		}
		must(t, db.Check())
	}
	store[v2](t, db, "t")
	check("d>depts")
	store[partial](t, db, "t")
	check("d>depts")
	store[v3](t, db, "t")
	check("d>depts")
	_, err = OpenStore[v4](db, "t")
	wantErr(t, err, ErrNoRef)
	must(t, store[dept0](t, db, "others").Insert(&dept0{"X"}))
	store[v4](t, db, "t")
	check("d>others")
	store[v1](t, db, "t")
	check("")
	_, err = OpenStore[newer](db, "t")
	wantErr(t, err, ErrNoRef) // "" is not any dept
	store[newerNil](t, db, "t")
	check("d>depts e>depts")
}

func TestCascade(t *testing.T) {
	db := emptyDB(t)
	type Invoice struct {
		ID     int64 `goisam:"id,key,serial"`
		Client int64 `goisam:"client,index,ref=clients"`
	}
	type Line struct {
		Invoice int64 `goisam:"invoice,key:1,ref=invoices:cascade"`
		Num     int   `goisam:"num,key:2"`
	}
	type Folder struct {
		ID     int64  `goisam:"id,key,serial"`
		Parent *int64 `goisam:"parent,index,ref=folders:cascade"`
	}
	type data struct {
		Lines    *Store[Line]    `goisam:"lines"`
		Invoices *Store[Invoice] `goisam:"invoices"`
		Clients  *Store[client]  `goisam:"clients"`
		Folders  *Store[Folder]  `goisam:"folders"`
	}
	d, err := OpenAll[data](db)
	must(t, err)
	before := db.Stats().TxID
	must2(OpenAll[data](db))
	if db.Stats().TxID != before {
		t.Fatal("opening again must not write")
	}
	c := client{Name: "Anna"}
	must(t, d.Clients.Insert(&c))
	f, g := Invoice{Client: c.ID}, Invoice{Client: c.ID}
	must(t, d.Invoices.Insert(&f, &g))
	must(t, d.Lines.Insert(&Line{f.ID, 1}, &Line{f.ID, 2}, &Line{g.ID, 1}))
	wantErr(t, d.Clients.Delete(c.ID), ErrInUse)
	must(t, d.Invoices.Delete(f.ID))
	if n := must2(d.Lines.By("").Count()); n != 1 {
		t.Fatal(n)
	}

	// Those that the query selects may have already gone with the previous ones.
	a := Folder{}
	must(t, d.Folders.Insert(&a))
	b := Folder{Parent: &a.ID}
	must(t, d.Folders.Insert(&b, &Folder{Parent: &a.ID}))
	must(t, d.Folders.Insert(&Folder{Parent: &b.ID}))
	if n, err := d.Folders.By("").Delete(); n != 4 || err != nil {
		t.Fatal(n, err)
	}

	// Changing only the cascade of the tag.
	type Line2 struct {
		Invoice int64 `goisam:"invoice,key:1,ref=invoices"`
		Num     int   `goisam:"num,key:2"`
	}
	store[Line2](t, db, "lines")
	wantErr(t, d.Invoices.Delete(g.ID), ErrInUse)
	store[Line](t, db, "lines")
	must(t, d.Invoices.Delete(g.ID))
	must(t, d.Clients.Delete(c.ID))
	must(t, db.Check())
}
