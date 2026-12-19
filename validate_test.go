package goisam

import (
	"errors"
	"strings"
	"testing"
)

var errNoName = errors.New("the name is missing")

// valid validates with a pointer receiver, and it also fixes the name.
type valid struct {
	ID    int64  `goisam:"id,key,serial"`
	Name  string `goisam:"name"`
	calls int
}

func (v *valid) Validate() error {
	v.calls++
	if v.Name = strings.TrimSpace(v.Name); v.Name == "" {
		return errNoName
	}
	return nil
}

type byValue struct {
	K int `goisam:"k,key"`
}

func (p byValue) Validate() error {
	if p.K < 0 {
		return errNoName
	}
	return nil
}

type embedded struct {
	X int `goisam:"x"`
	byValue
}

func TestValidate(t *testing.T) {
	db := emptyDB(t)
	s := store[valid](t, db, "t")
	bad := func(err error) {
		t.Helper()
		wantErr(t, err, ErrInvalid)
		wantErr(t, err, errNoName)
	}
	a := valid{Name: "  Anna "}
	must(t, s.Insert(&a))
	if a.Name != "Anna" || a.calls != 1 {
		t.Fatal(a)
	}
	if got := must2(s.Get(1)); got.Name != "Anna" || got.calls != 0 {
		t.Fatal(got)
	}
	u := valid{Name: "Biel"}
	must(t, s.Upsert(&u)) // inserts: it is also validated only once
	if u.calls != 1 || u.ID != 2 {
		t.Fatal(u)
	}

	before := db.Stats().TxID
	bad(s.Insert(&valid{Name: " "}))
	bad(s.Update(&valid{ID: 1}))
	bad(s.Upsert(&valid{ID: 1}))
	bad(s.Modify(func(v *valid) { v.Name = "" }, 1))
	if db.Stats().TxID != before {
		t.Fatal("nothing should have been written")
	}

	// They are all validated before saving any, even if the error is ignored.
	c := valid{Name: "Carla"}
	must(t, db.Update(func(tx *Tx) error {
		bad(s.With(tx).Insert(&c, &valid{}))
		return nil
	}))
	if n := must2(s.By("").Count()); n != 2 || c.ID != 0 {
		t.Fatal(n, c)
	}

	_, err := s.By("").Update(func(v *valid) { v.Name = strings.TrimPrefix(v.Name, "Biel") })
	bad(err)
	must2(s.By("").Update(func(v *valid) { v.Name += "  " }))
	if got := must2(s.Get(2)); got.Name != "Biel" {
		t.Fatalf("%q", got.Name)
	}

	bad(store[byValue](t, db, "v").Insert(&byValue{-1}))
	i := store[embedded](t, db, "i")
	bad(i.Insert(&embedded{byValue: byValue{-1}}))
	must(t, i.Insert(&embedded{byValue: byValue{1}}))
}

// movingKey has a Validate that changes the primary key.
type movingKey struct {
	K int `goisam:"k,key"`
	N int `goisam:"n"`
}

func (c *movingKey) Validate() error { c.K += c.N; return nil }

func TestValidateCannotChangeKeyInQueryUpdate(t *testing.T) {
	s := store[movingKey](t, emptyDB(t), "t")
	must(t, s.Insert(&movingKey{K: 1}, &movingKey{K: 2}))
	_, err := s.By("").Update(func(c *movingKey) { c.N = 1 })
	wantErr(t, err, ErrBadRow)
}
