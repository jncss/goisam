package goisam

import (
	"strings"
	"testing"
)

type refNode struct {
	ID   int64  `goisam:"id,key"`
	Pare *int64 `goisam:"pare,index,ref=nodes"`
}

// Els registres que s'esborren alhora es poden referir en cercle, i si algun no es
// pot esborrar, no se n'esborra cap encara que s'ignori l'error.
func TestDeleteAtOnce(t *testing.T) {
	db := emptyDB(t)
	s := store[refNode](t, db, "nodes")
	one, two := int64(1), int64(2)
	must(t, s.Insert(&refNode{ID: 1}, &refNode{2, &one}, &refNode{ID: 3}))
	must(t, s.Update(&refNode{1, &two}))
	must(t, db.Update(func(tx *Tx) error {
		n, err := s.With(tx).Where(func(n *refNode) bool { return n.ID != 2 }).Delete()
		wantErr(t, err, ErrInUse)
		if n != 0 {
			t.Error(n)
		}
		return nil
	}))
	if n := must2(s.By("").Count()); n != 3 {
		t.Fatal(n)
	}
	if n, err := s.By("").Delete(); n != 3 || err != nil {
		t.Fatal(n, err)
	}
}

func TestDeleteAllOfTable(t *testing.T) {
	db := emptyDB(t)
	s := store[refNode](t, db, "nodes")
	must(t, s.Insert(&refNode{ID: 1}, &refNode{ID: 2}))
	must(t, db.Update(func(tx *Tx) error {
		tb := must2(tx.Table("nodes"))
		wantErr(t, tb.DeleteAll([]any{1}, []any{9}), ErrNotFound)
		if n := must2(s.With(tx).By("").Count()); n != 2 {
			t.Error("no n'havia d'esborrar cap")
		}
		must(t, tb.DeleteAll())
		return tb.DeleteAll([]any{1}, []any{2}, []any{1})
	}))
	if n := must2(s.By("").Count()); n != 0 {
		t.Fatal(n)
	}
}

func TestWithOtherDB(t *testing.T) {
	a, b := emptyDB(t), emptyDB(t)
	sa, sb := store[refNode](t, a, "nodes"), store[refNode](t, b, "nodes")
	must(t, b.Update(func(tx *Tx) error {
		wantErr(t, sa.With(tx).Insert(&refNode{ID: 7}), ErrNeedWith)
		_, err := sa.With(tx).By("").Delete()
		wantErr(t, err, ErrNeedWith)
		_, err = sa.With(tx).Get(7)
		wantErr(t, err, ErrNeedWith)
		return sb.With(tx).Insert(&refNode{ID: 8})
	}))
}

// Cercar un valor massa llarg per ser una clau no és cap error.
func TestLongSearch(t *testing.T) {
	type gent struct {
		Codi string `goisam:"codi,key"`
		Nom  string `goisam:"nom,index:text"`
	}
	s := store[gent](t, emptyDB(t), "gent")
	must(t, s.Insert(&gent{"a", "Anna"}, &gent{"b", "Biel"}))
	long := strings.Repeat("a", 5000)
	if n, err := s.By("nom").Prefix(long).Count(); n != 0 || err != nil {
		t.Error(n, err)
	}
	if n, err := s.By("nom").To(long).Count(); n != 0 || err != nil { // va abans d'"anna"
		t.Error(n, err)
	}
	if n, err := s.By("nom").From(long).Count(); n != 2 || err != nil {
		t.Error(n, err)
	}
	if n, err := s.By("nom").Eq(long).Count(); n != 0 || err != nil {
		t.Error(n, err)
	}
	_, err := s.Get(long)
	wantErr(t, err, ErrNotFound)
	wantErr(t, s.Delete(long), ErrNotFound)
	wantErr(t, s.Insert(&gent{Codi: long}), ErrKeyTooLarge)
}

type AmbTaules struct {
	Nodes *Store[refNode] `goisam:"nodes"`
}

func TestOpenAllEmbeddedPointer(t *testing.T) {
	type bad struct {
		*AmbTaules
		Altres *Store[refNode] `goisam:"altres"`
	}
	_, err := OpenAll[bad](emptyDB(t))
	wantErr(t, err, ErrSchema)
	if !strings.Contains(err.Error(), "sense punter") {
		t.Error(err)
	}
	type good struct {
		*strings.Builder
		AmbTaules
	}
	g := must2(OpenAll[good](emptyDB(t)))
	must(t, g.Nodes.Insert(&refNode{ID: 1}))
}

func TestCloseInsideUpdate(t *testing.T) {
	db := emptyDB(t)
	must(t, db.Update(func(*Tx) error {
		err := db.Close()
		wantErr(t, err, ErrBusy)
		if !strings.Contains(err.Error(), "Close") {
			t.Error(err)
		}
		return nil
	}))
}
