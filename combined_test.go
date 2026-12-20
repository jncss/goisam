package goisam

import (
	"errors"
	"path/filepath"
	"runtime"
	"testing"
)

// scribbled is never valid when bad is set.
type scribbled struct {
	ID   int    `goisam:"id,key"`
	Data []byte `goisam:"data"`
	Big  []byte `goisam:"big"` // it goes to overflow pages
	bad  bool
}

func (s *scribbled) Validate() error {
	if s.bad {
		return errors.New("bad")
	}
	return nil
}

// Writing on the bytes of a record must not change the pages in memory.
func TestModifyDoesNotTouchThePages(t *testing.T) {
	s := store[scribbled](t, emptyDB(t), "t")
	must(t, s.Insert(&scribbled{ID: 1, Data: []byte("abc"), Big: make([]byte, 9000)}))
	scribble := func(r *scribbled) { r.Data[0], r.Big[5], r.bad = 'X', 9, true }
	wantErr(t, s.Modify(scribble, 1), ErrInvalid)
	_, err := s.By("").Update(scribble)
	wantErr(t, err, ErrInvalid)
	r := must2(s.Get(1))
	scribble(&r)
	if r := must2(s.Get(1)); string(r.Data) != "abc" || r.Big[5] != 0 {
		t.Fatal("the stored record has changed")
	}
}

// Two programs with different versions of the structs, with everything renamed:
// also the primary key that a reference points to.
func TestRenameWithOpenAll(t *testing.T) {
	type client1 struct {
		ID   int    `goisam:"id,key,serial"`
		Name string `goisam:"name,index:text"`
	}
	type order1 struct {
		ID     int `goisam:"id,key,serial"`
		Client int `goisam:"client,index,ref=clients:cascade"`
	}
	type shop1 struct {
		Tables[shop1]
		Clients *Store[client1] `goisam:"clients"`
		Orders  *Store[order1]  `goisam:"orders"`
	}
	type client2 struct {
		Num  int    `goisam:"num,key,serial,was=id"`
		Full string `goisam:"full,index:text,was=name"`
	}
	type order2 struct {
		Num  int `goisam:"num,key,serial,was=id"`
		Cust int `goisam:"cust,index,ref=clients:cascade,was=client"`
	}
	type shop2 struct {
		Tables[shop2]
		Orders  *Store[order2]  `goisam:"orders"`
		Clients *Store[client2] `goisam:"clients"`
	}
	opts := &Options{NoSync: true, Shared: runtime.GOOS == "linux"}
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := Open(path, opts)
	must(t, err)
	defer db.Close()
	old := must2(OpenAll[shop1](db))
	must(t, old.Clients.Insert(&client1{Name: "Àngels"}, &client1{Name: "Biel"}))
	must(t, old.Orders.Insert(&order1{Client: 1}, &order1{Client: 1}, &order1{Client: 2}))

	other := db
	if opts.Shared {
		other, err = Open(path, opts)
		must(t, err)
		defer other.Close()
	}
	s := must2(OpenAll[shop2](other))

	// The old one, which is still open, neither reads nor writes anything wrong.
	_, err = old.Clients.Get(1)
	wantErr(t, err, ErrSchema)
	wantErr(t, old.Orders.Insert(&order1{Client: 1}), ErrSchema)
	_, err = OpenAll[shop1](db)
	wantErr(t, err, ErrSchema)

	if c := must2(s.Clients.By("full").Prefix("ang").First()); c != (client2{1, "Àngels"}) {
		t.Fatal(c)
	}
	wantErr(t, s.Orders.Insert(&order2{Cust: 7}), ErrNoRef)
	must(t, s.Clients.Delete(1)) // with its orders
	if l := must2(s.Orders.By("cust").Slice()); len(l) != 1 || l[0] != (order2{3, 2}) {
		t.Fatal(l)
	}
	must(t, other.Check())
}
