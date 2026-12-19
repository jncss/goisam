package goisam

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

type venda struct {
	ID     int64         `goisam:"id,key,serial"`
	Client int64         `goisam:"client,index"`
	Ciutat string        `goisam:"ciutat"`
	Total  int64         `goisam:"total"`
	Pes    float64       `goisam:"pes"`
	Temps  time.Duration `goisam:"temps"`
	Nota   *string       `goisam:"nota"`
}

func TestGroupModel(t *testing.T) {
	db, _ := newDB(t)
	s := store[venda](t, db, "vendes")
	rng := rand.New(rand.NewSource(1))
	var all []venda
	for range 400 {
		v := venda{Client: rng.Int63n(20), Ciutat: fmt.Sprint("c", rng.Intn(5)), Total: rng.Int63n(200) - 100,
			Pes: float64(rng.Intn(100)) / 4, Temps: time.Duration(rng.Intn(1000))}
		must(t, s.Insert(&v))
		all = append(all, v)
	}
	byClient := slices.Clone(all)
	slices.SortStableFunc(byClient, func(a, b venda) int { return cmp.Compare(a.Client, b.Client) })
	reversed := slices.Clone(byClient)
	slices.Reverse(reversed)
	odd := func(v *venda) bool { return v.Total%2 != 0 }
	filtered := slices.DeleteFunc(slices.Clone(all), func(v venda) bool { return !odd(&v) })
	largest := slices.Clone(all)
	slices.SortStableFunc(largest, func(a, b venda) int { return cmp.Compare(b.Total, a.Total) })

	total := func(v *venda) int64 { return v.Total }
	client := func(v *venda) int64 { return v.Client }
	type lloc struct {
		Client int64
		Ciutat string
	}
	for name, c := range map[string]struct {
		q    Query[venda]
		recs []venda
	}{
		"totes":    {s.By(""), all},
		"índex":    {s.By("client"), byClient},
		"al revés": {s.By("client").Reverse(), reversed},
		"rang":     {s.By("client").Eq(3), slices.DeleteFunc(slices.Clone(all), func(v venda) bool { return v.Client != 3 })},
		"Where":    {s.Where(odd), filtered},
		"Limit":    {s.By("client").Limit(50), byClient[:50]},
		"OrderBy":  {s.OrderBy(Desc(total)).Limit(10), largest[:10]},
		"cap":      {s.By("client").Eq(99), nil},
		"Limit 0":  {s.By("").Limit(0), nil},
	} {
		var want Summary[int64]
		var groups []Group[lloc, int64]
		for _, v := range c.recs {
			if want.Count == 0 || v.Total < want.Min {
				want.Min = v.Total
			}
			if want.Count == 0 || v.Total > want.Max {
				want.Max = v.Total
			}
			want.Count++
			want.Sum += v.Total
			k := lloc{v.Client, v.Ciutat}
			if !slices.ContainsFunc(groups, func(g Group[lloc, int64]) bool { return g.Key == k }) {
				sub := s.By("client").Eq(v.Client).Where(func(o *venda) bool {
					return o.Ciutat == v.Ciutat && slices.ContainsFunc(c.recs, func(r venda) bool { return r.ID == o.ID })
				})
				sum, err := Summarize(sub, total)
				must(t, err)
				groups = append(groups, Group[lloc, int64]{k, sum})
			}
		}
		got, err := Summarize(c.q, total)
		must(t, err)
		if got != want {
			t.Errorf("%s: %+v, volia %+v", name, got, want)
		}
		if sum, err := Sum(c.q, total); err != nil || sum != want.Sum {
			t.Errorf("%s: %d %v", name, sum, err)
		}
		gs, err := GroupBy(c.q, func(v *venda) lloc { return lloc{v.Client, v.Ciutat} }, total)
		must(t, err)
		if !slices.Equal(gs, groups) {
			t.Errorf("%s:\n%v\nvolia\n%v", name, gs, groups)
		}
		counts, err := CountBy(c.q, client)
		must(t, err)
		n := 0
		for _, k := range counts {
			n += k.Count
		}
		if n != want.Count || len(c.recs) > 0 && counts[0].Key != c.recs[0].Client {
			t.Errorf("%s: %v", name, counts)
		}
	}

	if d, err := Sum(s.By("").Limit(2), func(v *venda) time.Duration { return v.Temps }); err != nil || d != all[0].Temps+all[1].Temps {
		t.Fatal(d, err)
	}
	// Dins d'una transacció veu els canvis encara no confirmats.
	must(t, db.Update(func(tx *Tx) error {
		s := s.With(tx)
		before, err := Sum(s.By(""), total)
		must(t, err)
		must(t, s.Insert(&venda{Total: 1000}))
		if after, err := Sum(s.By(""), total); err != nil || after != before+1000 {
			t.Fatal(before, after, err)
		}
		return nil
	}))
}

func TestSummaryMean(t *testing.T) {
	if m := (Summary[int]{}).Mean(); m != 0 {
		t.Fatal(m)
	}
	if m := (Summary[int]{Count: 2, Sum: 5}).Mean(); m != 2.5 {
		t.Fatal(m)
	}
}

func TestSumOverflow(t *testing.T) {
	check := func(ok bool, err error) {
		t.Helper()
		if ok {
			must(t, err)
		} else {
			wantErr(t, err, ErrSumOverflow)
		}
	}
	var a Summary[int8]
	check(true, a.add(100))
	check(true, a.add(27))
	check(false, a.add(1))
	check(true, a.add(-128))
	check(true, a.add(-127))
	check(false, a.add(-1))
	var b Summary[uint8]
	check(true, b.add(255))
	check(false, b.add(255))
	check(true, b.add(0))
	var c Summary[float64]
	for _, v := range []float64{math.MaxFloat64, math.MaxFloat64, math.Inf(-1), 1, math.NaN()} {
		check(true, c.add(v))
	}

	db, _ := newDB(t)
	s := store[venda](t, db, "vendes")
	must(t, s.Insert(&venda{Client: 1, Total: math.MaxInt64}, &venda{Client: 2, Total: 1}, &venda{Client: 2, Total: 2}))
	total := func(v *venda) int64 { return v.Total }
	if sum, err := Sum(s.By(""), total); !errors.Is(err, ErrSumOverflow) || sum != 0 {
		t.Fatal(sum, err)
	}
	if gs, err := GroupBy(s.By(""), func(v *venda) int64 { return v.Client }, total); err != nil || gs[0].Sum != math.MaxInt64 || gs[1].Sum != 3 {
		t.Fatal(gs, err) // cada grup hi cap
	}
	gs, err := GroupBy(s.By(""), func(*venda) bool { return true }, total)
	wantErr(t, err, ErrSumOverflow)
	if gs != nil {
		t.Fatal(gs)
	}
}

func TestGroupErrors(t *testing.T) {
	db, _ := newDB(t)
	s := store[venda](t, db, "vendes")
	one := func(*venda) int { return 1 }
	_, err := Sum(s.By("res"), one)
	wantErr(t, err, ErrNoIndex)
	_, err = CountBy(s.By("client").Eq("x"), one)
	wantErr(t, err, ErrKeyType)
	_, err = CountBy(s.By(""), func(v *venda) *string { return v.Nota })
	wantErr(t, err, ErrKeyType)
	must(t, db.Update(func(tx *Tx) error {
		_, err := Sum(s.By(""), one)
		wantErr(t, err, ErrNeedWith)
		return nil
	}))
}

func TestCountByOrder(t *testing.T) {
	db, _ := newDB(t)
	s := store[venda](t, db, "vendes")
	for _, c := range []string{"Vic", "Olot", "Vic", "Berga", "Olot", "Vic"} {
		must(t, s.Insert(&venda{Ciutat: c}))
	}
	got, err := CountBy(s.By(""), func(v *venda) string { return v.Ciutat })
	must(t, err)
	if want := []KeyCount[string]{{"Vic", 3}, {"Olot", 2}, {"Berga", 1}}; !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func ExampleGroupBy() {
	type Factura struct {
		Num    int64  `goisam:"num,key,serial"`
		Client string `goisam:"client,index"`
		Total  int64  `goisam:"total"` // en cèntims
	}
	dir, _ := os.MkdirTemp("", "goisam")
	defer os.RemoveAll(dir)
	db, err := Open(filepath.Join(dir, "f.db"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	factures, err := OpenStore[Factura](db, "factures")
	if err != nil {
		log.Fatal(err)
	}
	factures.Insert(&Factura{Client: "Biel", Total: 500}, &Factura{Client: "Anna", Total: 1000}, &Factura{Client: "Biel", Total: 2500})

	grups, err := GroupBy(factures.By("client"),
		func(f *Factura) string { return f.Client },
		func(f *Factura) int64 { return f.Total })
	if err != nil {
		log.Fatal(err)
	}
	for _, g := range grups {
		fmt.Println(g.Key, g.Count, g.Sum, g.Mean())
	}
	// Output:
	// Anna 1 1000 1000
	// Biel 2 3000 1500
}
