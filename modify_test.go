package goisam

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand"
	"reflect"
	"slices"
	"sync"
	"testing"
)

func TestQueryUpdate(t *testing.T) {
	s := clientStore(t) // C Girona 30, B Reus 50, A Girona 40, D Vic 30
	n, err := s.By("city_name").Eq("Girona").Update(func(c *client) { c.Age += 100 })
	if must(t, err); n != 2 {
		t.Fatal(n)
	}
	if got := names(t, s.Where(func(c *client) bool { return c.Age > 100 })); got != "CA" {
		t.Fatal(got)
	}
	// Changing the field being walked must not repeat or skip any record.
	n, err = s.By("age").Update(func(c *client) { c.Age -= 60 })
	if must(t, err); n != 4 {
		t.Fatal(n)
	}
	n, err = s.OrderBy(Asc(name)).Limit(2).Update(func(c *client) { c.City = "Salt" })
	if must(t, err); n != 2 {
		t.Fatal(n)
	}
	if got := names(t, s.By("city_name").Eq("Salt")); got != "AB" {
		t.Fatal(got)
	}
	n, err = s.Where(func(*client) bool { return false }).Update(func(*client) { t.Error("it must not be called") })
	if must(t, err); n != 0 {
		t.Fatal(n)
	}
	must(t, s.db.Check())
}

func TestModify(t *testing.T) {
	s := clientStore(t)
	must(t, s.Modify(func(c *client) { c.City = "Olot"; c.Age++ }, 1))
	want := client{ID: 1, Name: "Carla", City: "Olot", TaxID: ptr("C"), Age: 31}
	if c, err := s.Get(1); err != nil || !reflect.DeepEqual(c, want) {
		t.Fatalf("%+v, %v", c, err)
	}
	if got := names(t, s.By("city_name").Eq("Olot")); got != "C" {
		t.Fatal(got)
	}
	never := func(*client) { t.Error("it must not be called") }
	wantErr(t, s.Modify(never, 99), ErrNotFound)
	wantErr(t, s.Modify(never, "x"), ErrKeyType)
	if s.Modify(never) == nil || s.Modify(never, 1, 2) == nil {
		t.Error("the whole key is needed, and nothing else")
	}
	wantErr(t, s.Modify(func(c *client) { c.ID = 2 }, 1), ErrBadRow)
	wantErr(t, s.Modify(func(c *client) { c.TaxID = ptr("C") }, 2), ErrDuplicate)
	if c := must2(s.Get(2)); c.Name != "Bernat" || c.TaxID != nil {
		t.Fatal(c)
	}

	// Within a transaction it sees what has been done, and it is undone with it.
	boom := errors.New("boom")
	wantErr(t, s.db.Update(func(tx *Tx) error {
		in := s.With(tx)
		must(t, in.Modify(func(c *client) { c.Age = 1 }, 1))
		must(t, in.Modify(func(c *client) { c.Age++ }, 1))
		if c := must2(in.Get(1)); c.Age != 2 {
			t.Error(c.Age)
		}
		wantErr(t, s.Modify(never, 1), ErrNeedWith)
		return boom
	}), boom)
	wantErr(t, s.db.View(func(tx *Tx) error { return s.With(tx).Modify(func(*client) {}, 1) }), ErrReadOnly)
	if c := must2(s.Get(1)); c.Age != 31 {
		t.Fatal(c.Age)
	}

	// No change is lost with many goroutines.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if err := s.Modify(func(c *client) { c.Age++ }, 1); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if c := must2(s.Get(1)); c.Age != 431 {
		t.Fatal(c.Age)
	}
}

func TestQueryUpdateIsAllOrNothing(t *testing.T) {
	s := clientStore(t)
	before := must2(s.By("").Slice())
	same := func(what string) {
		t.Helper()
		after := must2(s.By("").Slice())
		if fmt.Sprint(len(after), after[0].Age, after[1].Age, after[2].Age) != fmt.Sprint(len(before), before[0].Age, before[1].Age, before[2].Age) {
			t.Fatalf("%s: it was left half done: %v", what, after)
		}
	}
	n, err := s.By("").Update(func(c *client) { c.Age++; c.TaxID = ptr("X") })
	if wantErr(t, err, ErrDuplicate); n != 0 {
		t.Fatal(n)
	}
	same("duplicate")
	_, err = s.By("").Update(func(c *client) {
		if c.Age++; c.Name == "Anna" {
			c.ID = 2 // it belongs to another record: it must not overwrite it
		}
	})
	wantErr(t, err, ErrBadRow)
	same("changed key")
	boom := errors.New("boom")
	func() {
		defer func() {
			if recover() != boom {
				t.Fatal("the panic did not arrive")
			}
		}()
		s.By("").Update(func(c *client) {
			if c.Age++; c.Name == "Anna" {
				panic(boom)
			}
		})
	}()
	same("panic")
	_, err = s.By("nothing").Update(func(*client) {})
	wantErr(t, err, ErrNoIndex)
	_, err = s.By("nothing").Delete()
	wantErr(t, err, ErrNoIndex)
}

func TestQueryDelete(t *testing.T) {
	s := clientStore(t)
	n, err := s.OrderBy(Desc(age)).Limit(1).Delete()
	if must(t, err); n != 1 {
		t.Fatal(n)
	}
	if got := names(t, s.By("")); got != "CAD" {
		t.Fatal(got)
	}
	undo := errors.New("undo")
	wantErr(t, s.db.Update(func(tx *Tx) error {
		s := s.With(tx)
		must(t, s.Insert(&client{Name: "Eva", Age: 1}))
		n, err := s.Where(func(c *client) bool { return c.Age < 40 }).Delete() // it sees Eva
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

// Keys that cannot be compared with ==, and fields that T does not know.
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
	n, err := s.By("").Update(func(r *narrow) { r.N *= 10; r.F = math.Copysign(r.F, -1) }) // -0 is the same key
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
	if r := must2(s.By("").First()); string(r.K) != "a" { // rec shares no memory with the cache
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
			c := client{Name: fmt.Sprint(rng.Intn(1000)), City: fmt.Sprint(rng.Intn(5)), Age: rng.Intn(50)}
			must(t, s.Insert(&c))
			model[c.ID] = c
		}
		city, mod := fmt.Sprint(rng.Intn(5)), 2+rng.Intn(3)
		match := func(c *client) bool { return c.City == city && c.Age%mod == 0 }
		q := []Query[client]{s.Where(match), s.By("city_name").Eq(city).Where(match), s.By("age").Where(match)}[rng.Intn(3)]
		change := func(c *client) { c.Age += 7; c.City = fmt.Sprint(c.Age % 5) }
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
			t.Fatalf("%d records, want %d", n, want)
		}
		got := must2(s.By("").Slice())
		if len(got) != len(model) || slices.ContainsFunc(got, func(c client) bool { return model[c.ID] != c }) {
			t.Fatal("it does not match the model")
		}
	}
	must(t, s.db.Check())
}
