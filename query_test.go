package goisam

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func edat(c *client) int   { return c.Edat }
func nom(c *client) string { return c.Nom }

func TestWhereOrderBy(t *testing.T) {
	s := clientStore(t) // C Girona 30, B Reus 50, A Girona 40, D Vic 30
	old := func(c *client) bool { return c.Edat >= 40 }
	noNIF := func(c *client) bool { return c.NIF == nil }
	base := s.Where(noNIF)
	for i, tc := range []struct {
		q    Query[client]
		want string
	}{
		{s.Where(old), "BA"},
		{s.Where(old).Reverse(), "AB"},
		{s.Where(old).Limit(1), "B"},
		{s.Where(old).Limit(0), ""},
		{s.By("ciutat_nom").Where(old), "AB"},
		{s.By("ciutat_nom").Eq("Girona").Where(old), "A"},
		{base, "BAD"},
		{base.Where(old), "BA"},
		{base.Where(func(c *client) bool { return c.Edat == 30 }), "D"}, // base no ha canviat
		{base.Where(old).Where(func(c *client) bool { return c.Nom == "Anna" }), "A"},
		{s.OrderBy(Asc(nom)), "ABCD"},
		{s.OrderBy(Desc(nom)), "DCBA"},
		{s.OrderBy(Asc(nom)).Reverse(), "DCBA"},
		{s.OrderBy(Asc(nom)).Limit(2), "AB"},
		{s.OrderBy(Asc(nom)).Reverse().Limit(2), "DC"},
		{s.OrderBy(Asc(nom)).Limit(0), ""},
		{s.OrderBy(Asc(edat)), "CDAB"}, // empat: clau primària
		{s.OrderBy(Asc(edat)).Reverse(), "BADC"},
		{s.OrderBy(Asc(edat), Desc(nom)), "DCAB"},
		{s.By("ciutat_nom").Reverse().OrderBy(Asc(edat)), "BADC"},
		{s.OrderBy(Asc(edat)).OrderBy(Asc(nom)), "ABCD"}, // substitueix
		{s.OrderBy(Asc(nom)).OrderBy(), "CBAD"},
		{s.Where(old).OrderBy(Asc(nom)), "AB"},
		{s.OrderBy(Asc(nom)).Where(noNIF).Limit(2), "AB"},
	} {
		if got := names(t, tc.q); got != tc.want {
			t.Errorf("cas %d: %q, esperava %q", i, got, tc.want)
		}
		first, err := tc.q.First()
		if tc.want == "" {
			wantErr(t, err, ErrNotFound)
		} else if must(t, err); first.Nom[:1] != tc.want[:1] {
			t.Errorf("cas %d: el primer és %q", i, first.Nom)
		}
	}
}

// Les consultes s'han de comportar igual que filtrar i ordenar una llista.
func TestQueryModel(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	s := store[client](t, emptyDB(t), "clients")
	var all []client
	for i := range 500 {
		c := client{Nom: fmt.Sprint(i), Ciutat: fmt.Sprint(rng.Intn(5)), Edat: rng.Intn(20)}
		must(t, s.Insert(&c))
		all = append(all, c)
	}
	byCity := func(a, b *client) int { return cmp.Compare(a.Ciutat, b.Ciutat) }
	for range 400 {
		q, want := s.By(""), slices.Clone(all)
		if n := rng.Intn(3); n > 0 {
			mod, rest := 2+rng.Intn(4), rng.Intn(2)
			f := func(c *client) bool { return c.Edat%mod == rest }
			q, want = q.Where(f), slices.DeleteFunc(want, func(c client) bool { return !f(&c) })
		}
		switch rng.Intn(3) {
		case 0:
			q = q.OrderBy(byCity)
			slices.SortStableFunc(want, func(a, b client) int { return byCity(&a, &b) })
		case 1:
			q = q.OrderBy(byCity, Desc(edat))
			slices.SortStableFunc(want, func(a, b client) int { return cmp.Or(byCity(&a, &b), b.Edat-a.Edat) })
		}
		if rng.Intn(2) == 0 {
			q = q.Reverse()
			slices.Reverse(want)
		}
		if rng.Intn(3) > 0 {
			n := []int{0, 1, 5, 31, 32, 33, 100, 1000, int(^uint(0) >> 1)}[rng.Intn(9)]
			q, want = q.Limit(n), want[:min(n, len(want))]
		}
		got, err := q.Slice()
		must(t, err)
		if !slices.Equal(got, want) {
			t.Fatalf("%d registres, en volia %d", len(got), len(want))
		}
		n, err := q.Count()
		must(t, err)
		if n != len(want) {
			t.Fatalf("Count %d, volia %d", n, len(want))
		}
	}
}

func TestQueryStopsEarly(t *testing.T) {
	s := clientStore(t)
	calls := 0
	f := func(c *client) bool { calls++; return c.Nom == "Bernat" }
	if c, err := s.Where(f).First(); err != nil || c.Nom != "Bernat" || calls != 2 {
		t.Fatal(c, err, calls)
	}
	// Els errors surten encara que no calgui llegir res.
	for _, q := range []Query[client]{s.By("res").Limit(0), s.By("res").OrderBy(Asc(nom)), s.By("res").Where(f), s.By("").Eq("x").Limit(0)} {
		n := 0
		for _, err := range q.All() {
			if n++; err == nil {
				t.Fatal("esperava un error")
			}
		}
		if n != 1 {
			t.Fatalf("%d voltes", n)
		}
		if _, err := q.Count(); err == nil {
			t.Fatal("esperava un error a Count")
		}
	}
}

func TestOrderByModifyInsideLoop(t *testing.T) {
	s := clientStore(t)
	must(t, s.db.Update(func(tx *Tx) error {
		s := s.With(tx)
		for c, err := range s.OrderBy(Desc(edat)).All() {
			must(t, err)
			if c.Nom == "Anna" {
				break
			}
			must(t, s.Delete(c.ID))
		}
		return nil
	}))
	if got := names(t, s.By("")); got != "CAD" {
		t.Fatal(got)
	}
	// Un panic a Where no ha de deixar la transacció oberta.
	boom := errors.New("pum")
	func() {
		defer func() {
			if recover() != boom {
				t.Fatal("no ha arribat el panic")
			}
		}()
		s.Where(func(*client) bool { panic(boom) }).Count()
	}()
	for range 3 {
		must(t, s.Delete(must2(s.By("").First()).ID))
	}
	if st := s.db.Stats(); st.PendingPages > 20 {
		t.Fatalf("ha quedat un lector obert: %+v", st)
	}
}

func must2[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// Dues consultes fetes a partir d'una altra no s'han de trepitjar els filtres.
func TestQueriesAreIndependent(t *testing.T) {
	s := clientStore(t)
	base := s.By("")
	is := func(n string) func(*client) bool { return func(c *client) bool { return c.Nom == n } }
	for range 8 {
		a, b := base.Where(is("Anna")), base.Where(is("Bernat"))
		if x, y := names(t, a), names(t, b); x != "A" || y != "B" {
			t.Fatal(x, y)
		}
		base = base.Where(func(*client) bool { return true })
	}
}

func ExampleQuery_OrderBy() {
	type Persona struct {
		Nom  string `goisam:"nom,key"`
		Edat int    `goisam:"edat"`
	}
	dir, _ := os.MkdirTemp("", "goisam")
	defer os.RemoveAll(dir)
	db, err := Open(filepath.Join(dir, "p.db"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	gent, err := OpenStore[Persona](db, "gent")
	if err != nil {
		log.Fatal(err)
	}
	gent.Insert(&Persona{"Anna", 34}, &Persona{"Biel", 12}, &Persona{"Carla", 51}, &Persona{"David", 34})

	q := gent.Where(func(p *Persona) bool { return p.Edat >= 18 }).
		OrderBy(
			Desc(func(p *Persona) int { return p.Edat }),
			Asc(func(p *Persona) string { return p.Nom }))
	for p, err := range q.Limit(2).All() {
		fmt.Println(p.Nom, p.Edat, err)
	}
	// Output:
	// Carla 51 <nil>
	// Anna 34 <nil>
}
