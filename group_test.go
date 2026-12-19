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

type sale struct {
	ID     int64         `goisam:"id,key,serial"`
	Client int64         `goisam:"client,index"`
	City   string        `goisam:"city"`
	Total  int64         `goisam:"total"`
	Weight float64       `goisam:"weight"`
	Time   time.Duration `goisam:"time"`
	Note   *string       `goisam:"note"`
}

func TestGroupModel(t *testing.T) {
	db, _ := newDB(t)
	s := store[sale](t, db, "sales")
	rng := rand.New(rand.NewSource(1))
	var all []sale
	for range 400 {
		v := sale{Client: rng.Int63n(20), City: fmt.Sprint("c", rng.Intn(5)), Total: rng.Int63n(200) - 100,
			Weight: float64(rng.Intn(100)) / 4, Time: time.Duration(rng.Intn(1000))}
		must(t, s.Insert(&v))
		all = append(all, v)
	}
	byClient := slices.Clone(all)
	slices.SortStableFunc(byClient, func(a, b sale) int { return cmp.Compare(a.Client, b.Client) })
	reversed := slices.Clone(byClient)
	slices.Reverse(reversed)
	odd := func(v *sale) bool { return v.Total%2 != 0 }
	filtered := slices.DeleteFunc(slices.Clone(all), func(v sale) bool { return !odd(&v) })
	largest := slices.Clone(all)
	slices.SortStableFunc(largest, func(a, b sale) int { return cmp.Compare(b.Total, a.Total) })

	total := func(v *sale) int64 { return v.Total }
	client := func(v *sale) int64 { return v.Client }
	type place struct {
		Client int64
		City   string
	}
	for name, c := range map[string]struct {
		q    Query[sale]
		recs []sale
	}{
		"all":       {s.By(""), all},
		"index":     {s.By("client"), byClient},
		"backwards": {s.By("client").Reverse(), reversed},
		"range":     {s.By("client").Eq(3), slices.DeleteFunc(slices.Clone(all), func(v sale) bool { return v.Client != 3 })},
		"Where":     {s.Where(odd), filtered},
		"Limit":     {s.By("client").Limit(50), byClient[:50]},
		"OrderBy":   {s.OrderBy(Desc(total)).Limit(10), largest[:10]},
		"none":      {s.By("client").Eq(99), nil},
		"Limit 0":   {s.By("").Limit(0), nil},
	} {
		var want Summary[int64]
		var groups []Group[place, int64]
		for _, v := range c.recs {
			if want.Count == 0 || v.Total < want.Min {
				want.Min = v.Total
			}
			if want.Count == 0 || v.Total > want.Max {
				want.Max = v.Total
			}
			want.Count++
			want.Sum += v.Total
			k := place{v.Client, v.City}
			if !slices.ContainsFunc(groups, func(g Group[place, int64]) bool { return g.Key == k }) {
				sub := s.By("client").Eq(v.Client).Where(func(o *sale) bool {
					return o.City == v.City && slices.ContainsFunc(c.recs, func(r sale) bool { return r.ID == o.ID })
				})
				sum, err := Summarize(sub, total)
				must(t, err)
				groups = append(groups, Group[place, int64]{k, sum})
			}
		}
		got, err := Summarize(c.q, total)
		must(t, err)
		if got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
		if sum, err := Sum(c.q, total); err != nil || sum != want.Sum {
			t.Errorf("%s: %d %v", name, sum, err)
		}
		gs, err := GroupBy(c.q, func(v *sale) place { return place{v.Client, v.City} }, total)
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

	if d, err := Sum(s.By("").Limit(2), func(v *sale) time.Duration { return v.Time }); err != nil || d != all[0].Time+all[1].Time {
		t.Fatal(d, err)
	}
	// Within a transaction it sees the changes not yet committed.
	must(t, db.Update(func(tx *Tx) error {
		s := s.With(tx)
		before, err := Sum(s.By(""), total)
		must(t, err)
		must(t, s.Insert(&sale{Total: 1000}))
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
	s := store[sale](t, db, "sales")
	must(t, s.Insert(&sale{Client: 1, Total: math.MaxInt64}, &sale{Client: 2, Total: 1}, &sale{Client: 2, Total: 2}))
	total := func(v *sale) int64 { return v.Total }
	if sum, err := Sum(s.By(""), total); !errors.Is(err, ErrSumOverflow) || sum != 0 {
		t.Fatal(sum, err)
	}
	if gs, err := GroupBy(s.By(""), func(v *sale) int64 { return v.Client }, total); err != nil || gs[0].Sum != math.MaxInt64 || gs[1].Sum != 3 {
		t.Fatal(gs, err) // each group fits
	}
	gs, err := GroupBy(s.By(""), func(*sale) bool { return true }, total)
	wantErr(t, err, ErrSumOverflow)
	if gs != nil {
		t.Fatal(gs)
	}
}

func TestGroupErrors(t *testing.T) {
	db, _ := newDB(t)
	s := store[sale](t, db, "sales")
	one := func(*sale) int { return 1 }
	_, err := Sum(s.By("nothing"), one)
	wantErr(t, err, ErrNoIndex)
	_, err = CountBy(s.By("client").Eq("x"), one)
	wantErr(t, err, ErrKeyType)
	_, err = CountBy(s.By(""), func(v *sale) *string { return v.Note })
	wantErr(t, err, ErrKeyType)
	must(t, db.Update(func(tx *Tx) error {
		_, err := Sum(s.By(""), one)
		wantErr(t, err, ErrNeedWith)
		return nil
	}))
}

func TestCountByOrder(t *testing.T) {
	db, _ := newDB(t)
	s := store[sale](t, db, "sales")
	for _, c := range []string{"Vic", "Olot", "Vic", "Berga", "Olot", "Vic"} {
		must(t, s.Insert(&sale{City: c}))
	}
	got, err := CountBy(s.By(""), func(v *sale) string { return v.City })
	must(t, err)
	if want := []KeyCount[string]{{"Vic", 3}, {"Olot", 2}, {"Berga", 1}}; !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func ExampleGroupBy() {
	type Invoice struct {
		Num    int64  `goisam:"num,key,serial"`
		Client string `goisam:"client,index"`
		Total  int64  `goisam:"total"` // in cents
	}
	dir, _ := os.MkdirTemp("", "goisam")
	defer os.RemoveAll(dir)
	db, err := Open(filepath.Join(dir, "f.db"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	invoices, err := OpenStore[Invoice](db, "invoices")
	if err != nil {
		log.Fatal(err)
	}
	invoices.Insert(&Invoice{Client: "Biel", Total: 500}, &Invoice{Client: "Anna", Total: 1000}, &Invoice{Client: "Biel", Total: 2500})

	groups, err := GroupBy(invoices.By("client"),
		func(f *Invoice) string { return f.Client },
		func(f *Invoice) int64 { return f.Total })
	if err != nil {
		log.Fatal(err)
	}
	for _, g := range groups {
		fmt.Println(g.Key, g.Count, g.Sum, g.Mean())
	}
	// Output:
	// Anna 1 1000 1000
	// Biel 2 3000 1500
}
