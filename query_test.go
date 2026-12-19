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

func age(c *client) int     { return c.Age }
func name(c *client) string { return c.Name }

func TestWhereOrderBy(t *testing.T) {
	s := clientStore(t) // C Girona 30, B Reus 50, A Girona 40, D Vic 30
	old := func(c *client) bool { return c.Age >= 40 }
	noTaxID := func(c *client) bool { return c.TaxID == nil }
	base := s.Where(noTaxID)
	for i, tc := range []struct {
		q    Query[client]
		want string
	}{
		{s.Where(old), "BA"},
		{s.Where(old).Reverse(), "AB"},
		{s.Where(old).Limit(1), "B"},
		{s.Where(old).Limit(0), ""},
		{s.By("city_name").Where(old), "AB"},
		{s.By("city_name").Eq("Girona").Where(old), "A"},
		{base, "BAD"},
		{base.Where(old), "BA"},
		{base.Where(func(c *client) bool { return c.Age == 30 }), "D"}, // base has not changed
		{base.Where(old).Where(func(c *client) bool { return c.Name == "Anna" }), "A"},
		{s.OrderBy(Asc(name)), "ABCD"},
		{s.OrderBy(Desc(name)), "DCBA"},
		{s.OrderBy(Asc(name)).Reverse(), "DCBA"},
		{s.OrderBy(Asc(name)).Limit(2), "AB"},
		{s.OrderBy(Asc(name)).Reverse().Limit(2), "DC"},
		{s.OrderBy(Asc(name)).Limit(0), ""},
		{s.OrderBy(Asc(age)), "CDAB"}, // tie: primary key
		{s.OrderBy(Asc(age)).Reverse(), "BADC"},
		{s.OrderBy(Asc(age), Desc(name)), "DCAB"},
		{s.By("city_name").Reverse().OrderBy(Asc(age)), "BADC"},
		{s.OrderBy(Asc(age)).OrderBy(Asc(name)), "ABCD"}, // replaces
		{s.OrderBy(Asc(name)).OrderBy(), "CBAD"},
		{s.Where(old).OrderBy(Asc(name)), "AB"},
		{s.OrderBy(Asc(name)).Where(noTaxID).Limit(2), "AB"},
	} {
		if got := names(t, tc.q); got != tc.want {
			t.Errorf("case %d: %q, expected %q", i, got, tc.want)
		}
		first, err := tc.q.First()
		if tc.want == "" {
			wantErr(t, err, ErrNotFound)
		} else if must(t, err); first.Name[:1] != tc.want[:1] {
			t.Errorf("case %d: the first one is %q", i, first.Name)
		}
	}
}

// Queries must behave the same as filtering and sorting a list.
func TestQueryModel(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	s := store[client](t, emptyDB(t), "clients")
	var all []client
	for i := range 500 {
		c := client{Name: fmt.Sprint(i), City: fmt.Sprint(rng.Intn(5)), Age: rng.Intn(20)}
		must(t, s.Insert(&c))
		all = append(all, c)
	}
	byCity := func(a, b *client) int { return cmp.Compare(a.City, b.City) }
	for range 400 {
		q, want := s.By(""), slices.Clone(all)
		if n := rng.Intn(3); n > 0 {
			mod, rest := 2+rng.Intn(4), rng.Intn(2)
			f := func(c *client) bool { return c.Age%mod == rest }
			q, want = q.Where(f), slices.DeleteFunc(want, func(c client) bool { return !f(&c) })
		}
		switch rng.Intn(3) {
		case 0:
			q = q.OrderBy(byCity)
			slices.SortStableFunc(want, func(a, b client) int { return byCity(&a, &b) })
		case 1:
			q = q.OrderBy(byCity, Desc(age))
			slices.SortStableFunc(want, func(a, b client) int { return cmp.Or(byCity(&a, &b), b.Age-a.Age) })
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
			t.Fatalf("%d records, want %d", len(got), len(want))
		}
		n, err := q.Count()
		must(t, err)
		if n != len(want) {
			t.Fatalf("Count %d, want %d", n, len(want))
		}
	}
}

func TestQueryStopsEarly(t *testing.T) {
	s := clientStore(t)
	calls := 0
	f := func(c *client) bool { calls++; return c.Name == "Bernat" }
	if c, err := s.Where(f).First(); err != nil || c.Name != "Bernat" || calls != 2 {
		t.Fatal(c, err, calls)
	}
	// Errors show up even if nothing has to be read.
	for _, q := range []Query[client]{s.By("nothing").Limit(0), s.By("nothing").OrderBy(Asc(name)), s.By("nothing").Where(f), s.By("").Eq("x").Limit(0)} {
		n := 0
		for _, err := range q.All() {
			if n++; err == nil {
				t.Fatal("expected an error")
			}
		}
		if n != 1 {
			t.Fatalf("%d iterations", n)
		}
		if _, err := q.Count(); err == nil {
			t.Fatal("expected an error in Count")
		}
	}
}

func TestOrderByModifyInsideLoop(t *testing.T) {
	s := clientStore(t)
	must(t, s.db.Update(func(tx *Tx) error {
		s := s.With(tx)
		for c, err := range s.OrderBy(Desc(age)).All() {
			must(t, err)
			if c.Name == "Anna" {
				break
			}
			must(t, s.Delete(c.ID))
		}
		return nil
	}))
	if got := names(t, s.By("")); got != "CAD" {
		t.Fatal(got)
	}
	// A panic in Where must not leave the transaction open.
	boom := errors.New("boom")
	func() {
		defer func() {
			if recover() != boom {
				t.Fatal("the panic did not arrive")
			}
		}()
		s.Where(func(*client) bool { panic(boom) }).Count()
	}()
	for range 3 {
		must(t, s.Delete(must2(s.By("").First()).ID))
	}
	if st := s.db.Stats(); st.PendingPages > 20 {
		t.Fatalf("a reader was left open: %+v", st)
	}
}

func must2[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// Two queries made from another one must not overwrite each other's filters.
func TestQueriesAreIndependent(t *testing.T) {
	s := clientStore(t)
	base := s.By("")
	is := func(n string) func(*client) bool { return func(c *client) bool { return c.Name == n } }
	for range 8 {
		a, b := base.Where(is("Anna")), base.Where(is("Bernat"))
		if x, y := names(t, a), names(t, b); x != "A" || y != "B" {
			t.Fatal(x, y)
		}
		base = base.Where(func(*client) bool { return true })
	}
}

func ExampleQuery_OrderBy() {
	type Person struct {
		Name string `goisam:"name,key"`
		Age  int    `goisam:"age"`
	}
	dir, _ := os.MkdirTemp("", "goisam")
	defer os.RemoveAll(dir)
	db, err := Open(filepath.Join(dir, "p.db"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	people, err := OpenStore[Person](db, "people")
	if err != nil {
		log.Fatal(err)
	}
	people.Insert(&Person{"Anna", 34}, &Person{"Biel", 12}, &Person{"Carla", 51}, &Person{"David", 34})

	q := people.Where(func(p *Person) bool { return p.Age >= 18 }).
		OrderBy(
			Desc(func(p *Person) int { return p.Age }),
			Asc(func(p *Person) string { return p.Name }))
	for p, err := range q.Limit(2).All() {
		fmt.Println(p.Name, p.Age, err)
	}
	// Output:
	// Carla 51 <nil>
	// Anna 34 <nil>
}
