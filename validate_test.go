package goisam

import (
	"errors"
	"strings"
	"testing"
)

var errSenseNom = errors.New("falta el nom")

// valid valida amb receptor punter, i també arregla el nom.
type valid struct {
	ID    int64  `goisam:"id,key,serial"`
	Nom   string `goisam:"nom"`
	calls int
}

func (v *valid) Validate() error {
	v.calls++
	if v.Nom = strings.TrimSpace(v.Nom); v.Nom == "" {
		return errSenseNom
	}
	return nil
}

type perValor struct {
	K int `goisam:"k,key"`
}

func (p perValor) Validate() error {
	if p.K < 0 {
		return errSenseNom
	}
	return nil
}

type incrustat struct {
	X int `goisam:"x"`
	perValor
}

func TestValidate(t *testing.T) {
	db := emptyDB(t)
	s := store[valid](t, db, "t")
	bad := func(err error) {
		t.Helper()
		wantErr(t, err, ErrInvalid)
		wantErr(t, err, errSenseNom)
	}
	a := valid{Nom: "  Anna "}
	must(t, s.Insert(&a))
	if a.Nom != "Anna" || a.calls != 1 {
		t.Fatal(a)
	}
	if got := must2(s.Get(1)); got.Nom != "Anna" || got.calls != 0 {
		t.Fatal(got)
	}
	u := valid{Nom: "Biel"}
	must(t, s.Upsert(&u)) // insereix: també es valida un sol cop
	if u.calls != 1 || u.ID != 2 {
		t.Fatal(u)
	}

	before := db.Stats().TxID
	bad(s.Insert(&valid{Nom: " "}))
	bad(s.Update(&valid{ID: 1}))
	bad(s.Upsert(&valid{ID: 1}))
	if db.Stats().TxID != before {
		t.Fatal("no s'havia d'escriure")
	}

	// Es validen tots abans de desar-ne cap, encara que s'ignori l'error.
	c := valid{Nom: "Carla"}
	must(t, db.Update(func(tx *Tx) error {
		bad(s.With(tx).Insert(&c, &valid{}))
		return nil
	}))
	if n := must2(s.By("").Count()); n != 2 || c.ID != 0 {
		t.Fatal(n, c)
	}

	_, err := s.By("").Update(func(v *valid) { v.Nom = strings.TrimPrefix(v.Nom, "Biel") })
	bad(err)
	must2(s.By("").Update(func(v *valid) { v.Nom += "  " }))
	if got := must2(s.Get(2)); got.Nom != "Biel" {
		t.Fatalf("%q", got.Nom)
	}

	bad(store[perValor](t, db, "v").Insert(&perValor{-1}))
	i := store[incrustat](t, db, "i")
	bad(i.Insert(&incrustat{perValor: perValor{-1}}))
	must(t, i.Insert(&incrustat{perValor: perValor{1}}))
}

// clauMobil té un Validate que canvia la clau primària.
type clauMobil struct {
	K int `goisam:"k,key"`
	N int `goisam:"n"`
}

func (c *clauMobil) Validate() error { c.K += c.N; return nil }

func TestValidateCannotChangeKeyInQueryUpdate(t *testing.T) {
	s := store[clauMobil](t, emptyDB(t), "t")
	must(t, s.Insert(&clauMobil{K: 1}, &clauMobil{K: 2}))
	_, err := s.By("").Update(func(c *clauMobil) { c.N = 1 })
	wantErr(t, err, ErrBadRow)
}
