package goisam

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand"
	"slices"
	"testing"
)

func TestQueryUpdate(t *testing.T) {
	s := clientStore(t) // C Girona 30, B Reus 50, A Girona 40, D Vic 30
	n, err := s.By("ciutat_nom").Eq("Girona").Update(func(c *client) { c.Edat += 100 })
	if must(t, err); n != 2 {
		t.Fatal(n)
	}
	if got := names(t, s.Where(func(c *client) bool { return c.Edat > 100 })); got != "CA" {
		t.Fatal(got)
	}
	// Canviar el camp que es recorre no ha de repetir ni saltar cap registre.
	n, err = s.By("edat").Update(func(c *client) { c.Edat -= 60 })
	if must(t, err); n != 4 {
		t.Fatal(n)
	}
	n, err = s.OrderBy(Asc(nom)).Limit(2).Update(func(c *client) { c.Ciutat = "Salt" })
	if must(t, err); n != 2 {
		t.Fatal(n)
	}
	if got := names(t, s.By("ciutat_nom").Eq("Salt")); got != "AB" {
		t.Fatal(got)
	}
	n, err = s.Where(func(*client) bool { return false }).Update(func(*client) { t.Error("no s'ha de cridar") })
	if must(t, err); n != 0 {
		t.Fatal(n)
	}
	must(t, s.db.Check())
}

func TestQueryUpdateIsAllOrNothing(t *testing.T) {
	s := clientStore(t)
	before := must2(s.By("").Slice())
	same := func(what string) {
		t.Helper()
		after := must2(s.By("").Slice())
		if fmt.Sprint(len(after), after[0].Edat, after[1].Edat, after[2].Edat) != fmt.Sprint(len(before), before[0].Edat, before[1].Edat, before[2].Edat) {
			t.Fatalf("%s: ha quedat a mitges: %v", what, after)
		}
	}
	n, err := s.By("").Update(func(c *client) { c.Edat++; c.NIF = ptr("X") })
	if wantErr(t, err, ErrDuplicate); n != 0 {
		t.Fatal(n)
	}
	same("duplicat")
	_, err = s.By("").Update(func(c *client) {
		if c.Edat++; c.Nom == "Anna" {
			c.ID = 2 // és d'un altre registre: no l'ha de trepitjar
		}
	})
	wantErr(t, err, ErrBadRow)
	same("clau canviada")
	boom := errors.New("pum")
	func() {
		defer func() {
			if recover() != boom {
				t.Fatal("no ha arribat el panic")
			}
		}()
		s.By("").Update(func(c *client) {
			if c.Edat++; c.Nom == "Anna" {
				panic(boom)
			}
		})
	}()
	same("panic")
	_, err = s.By("res").Update(func(*client) {})
	wantErr(t, err, ErrNoIndex)
	_, err = s.By("res").Delete()
	wantErr(t, err, ErrNoIndex)
}

func TestQueryDelete(t *testing.T) {
	s := clientStore(t)
	n, err := s.OrderBy(Desc(edat)).Limit(1).Delete()
	if must(t, err); n != 1 {
		t.Fatal(n)
	}
	if got := names(t, s.By("")); got != "CAD" {
		t.Fatal(got)
	}
	undo := errors.New("desfés")
	wantErr(t, s.db.Update(func(tx *Tx) error {
		s := s.With(tx)
		must(t, s.Insert(&client{Nom: "Eva", Edat: 1}))
		n, err := s.Where(func(c *client) bool { return c.Edat < 40 }).Delete() // veu l'Eva
		if must(t, err); n != 3 {
			t.Fatal(n)
		}
		if got := names(t, s.By("")); got != "A" {
			t.Fatal(got)
		}
		return undo
	}), undo)
	if got := names(t, s.By("")); got != "CAD" {
		t.Fatal(got)
	}
	must(t, s.db.View(func(tx *Tx) error {
		_, err := s.With(tx).By("").Delete()
		wantErr(t, err, ErrReadOnly)
		return nil
	}))
	n, err = s.By("").Delete()
	if must(t, err); n != 3 || names(t, s.By("")) != "" {
		t.Fatal(n)
	}
	must(t, s.db.Check())
}

// Claus que no es poden comparar amb ==, i camps que T no coneix.
func TestQueryUpdateKeysAndUnknownFields(t *testing.T) {
	type wide struct {
		K []byte  `goisam:"k,key:1"`
		F float64 `goisam:"f,key:2"`
		N int     `goisam:"n"`
		X string  `goisam:"x"`
	}
	type narrow struct {
		K []byte  `goisam:"k,key:1"`
		F float64 `goisam:"f,key:2"`
		N int     `goisam:"n"`
	}
	db := emptyDB(t)
	w := store[wide](t, db, "t")
	must(t, w.Insert(&wide{[]byte("a"), math.NaN(), 1, "ics"}, &wide{[]byte("b"), 0, 2, "ics"}))
	s := store[narrow](t, db, "t")
	n, err := s.By("").Update(func(r *narrow) { r.N *= 10; r.F = math.Copysign(r.F, -1) }) // -0 és la mateixa clau
	if must(t, err); n != 2 {
		t.Fatal(n)
	}
	for r, err := range w.All() {
		if must(t, err); r.X != "ics" || r.N < 10 {
			t.Fatalf("%+v", r)
		}
	}
	_, err = s.By("").Update(func(r *narrow) { r.K[0]++ })
	wantErr(t, err, ErrBadRow)
	if r := must2(s.By("").First()); string(r.K) != "a" { // rec no comparteix memòria amb la cache
		t.Fatalf("%q", r.K)
	}
	must(t, db.Check())
	n, err = s.By("").Delete()
	if must(t, err); n != 2 {
		t.Fatal(n)
	}
}

func TestQueryModifyModel(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	s := store[client](t, emptyDB(t), "clients")
	model := map[int64]client{}
	for range 300 {
		for range rng.Intn(6) {
			c := client{Nom: fmt.Sprint(rng.Intn(1000)), Ciutat: fmt.Sprint(rng.Intn(5)), Edat: rng.Intn(50)}
			must(t, s.Insert(&c))
			model[c.ID] = c
		}
		city, mod := fmt.Sprint(rng.Intn(5)), 2+rng.Intn(3)
		match := func(c *client) bool { return c.Ciutat == city && c.Edat%mod == 0 }
		q := []Query[client]{s.Where(match), s.By("ciutat_nom").Eq(city).Where(match), s.By("edat").Where(match)}[rng.Intn(3)]
		change := func(c *client) { c.Edat += 7; c.Ciutat = fmt.Sprint(c.Edat % 5) }
		del, want := rng.Intn(3) == 0, 0
		for id, c := range maps.Clone(model) {
			if match(&c) {
				want++
				if change(&c); del {
					delete(model, id)
				} else {
					model[id] = c
				}
			}
		}
		n, err := 0, error(nil)
		if del {
			n, err = q.Delete()
		} else {
			n, err = q.Update(change)
		}
		if must(t, err); n != want {
			t.Fatalf("%d registres, en volia %d", n, want)
		}
		got := must2(s.By("").Slice())
		if len(got) != len(model) || slices.ContainsFunc(got, func(c client) bool { return model[c.ID] != c }) {
			t.Fatal("no coincideix amb el model")
		}
	}
	must(t, s.db.Check())
}
