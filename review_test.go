package goisam

import (
	"strings"
	"testing"
)

type refNode struct {
	ID     int64  `goisam:"id,key"`
	Parent *int64 `goisam:"parent,index,ref=nodes"`
}

// Records deleted at the same time can refer to each other in a circle, and if
// one of them cannot be deleted, none is, even if the error is ignored.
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
			t.Error("it should not have deleted any")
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

// Searching for a value too long to be a key is not an error.
func TestLongSearch(t *testing.T) {
	type people struct {
		Code string `goisam:"code,key"`
		Name string `goisam:"name,index:text"`
	}
	s := store[people](t, emptyDB(t), "people")
	must(t, s.Insert(&people{"a", "Anna"}, &people{"b", "Biel"}))
	long := strings.Repeat("a", 5000)
	if n, err := s.By("name").Prefix(long).Count(); n != 0 || err != nil {
		t.Error(n, err)
	}
	if n, err := s.By("name").To(long).Count(); n != 0 || err != nil { // it goes before "anna"
		t.Error(n, err)
	}
	if n, err := s.By("name").From(long).Count(); n != 2 || err != nil {
		t.Error(n, err)
	}
	if n, err := s.By("name").Eq(long).Count(); n != 0 || err != nil {
		t.Error(n, err)
	}
	_, err := s.Get(long)
	wantErr(t, err, ErrNotFound)
	wantErr(t, s.Delete(long), ErrNotFound)
	wantErr(t, s.Insert(&people{Code: long}), ErrKeyTooLarge)
}

type WithTables struct {
	Nodes *Store[refNode] `goisam:"nodes"`
}

func TestOpenAllEmbeddedPointer(t *testing.T) {
	type bad struct {
		*WithTables
		Others *Store[refNode] `goisam:"others"`
	}
	_, err := OpenAll[bad](emptyDB(t))
	wantErr(t, err, ErrSchema)
	if !strings.Contains(err.Error(), "without a pointer") {
		t.Error(err)
	}
	type good struct {
		*strings.Builder
		WithTables
	}
	g := must2(OpenAll[good](emptyDB(t)))
	must(t, g.Nodes.Insert(&refNode{ID: 1}))
}

func TestCloseInsideUpdate(t *testing.T) {
	db := emptyDB(t)
	must(t, db.Update(func(*Tx) error {
		err := db.Close()
		wantErr(t, err, ErrNeedWith)
		if !strings.Contains(err.Error(), "Close") {
			t.Error(err)
		}
		return nil
	}))
}
