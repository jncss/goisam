package goisam

import "testing"

func TestStoreClear(t *testing.T) {
	db := emptyDB(t)
	e, err := OpenAll[company](db)
	must(t, err)
	must(t, e.Depts.Insert(&dept{Code: "X"}))
	for range 200 {
		must(t, e.People.Insert(&person{Name: "x", Dept: "X"}))
	}
	wantErr(t, e.Depts.Clear(), ErrInUse)
	must(t, e.People.Clear()) // they refer to each other and to depts
	if n, err := e.People.By("").Count(); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	must(t, e.Depts.Clear())
	must(t, e.Depts.Insert(&dept{Code: "X"}))
	p := person{Name: "y", Dept: "X"}
	must(t, e.People.Insert(&p))
	if p.ID != 201 {
		t.Fatal("the numbering must go on:", p.ID)
	}
	must(t, db.Update(func(tx *Tx) error {
		wantErr(t, e.People.Clear(), ErrNeedWith)
		return e.People.With(tx).Clear()
	}))
	must(t, db.Check())
}
