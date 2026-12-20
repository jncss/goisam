package goisam

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"time"
)

type paged struct {
	A    int     `goisam:"a,key:1,index=ba:2:desc"`
	K    string  `goisam:"k,key:2:desc"`
	B    *int    `goisam:"b,index=ba:1,index=b:desc"`
	Text string  `goisam:"text,index:text"`
	F    float64 `goisam:"f,index=fb:1,index=fb2:1:desc"`
	G    bool    `goisam:"g,index=fb:2"`
}

// TestAfterRecord splits random queries into pages and compares them with the
// whole query.
func TestAfterRecord(t *testing.T) {
	s := store[paged](t, emptyDB(t), "t")
	rng := rand.New(rand.NewSource(1))
	random := func() paged {
		p := paged{A: rng.Intn(6), K: string(rune('a' + rng.Intn(6))), F: float64(rng.Intn(3)), G: rng.Intn(2) == 0,
			Text: []string{"", "ana", "Anna", "ANNA", "Ànna", "b"}[rng.Intn(6)]}
		if rng.Intn(3) > 0 {
			p.B = ptr(rng.Intn(3))
		}
		return p
	}
	for range 40 {
		p := random()
		must(t, s.Upsert(&p))
	}
	orders := []func(a, b *paged) int{
		Asc(func(p *paged) float64 { return p.F }), Desc(func(p *paged) int { return p.A }),
		Asc(func(p *paged) string { return Fold(p.Text) }),
	}
	for i := range 1500 {
		r, r2 := random(), random()
		var q Query[paged]
		what := ""
		switch rng.Intn(6) {
		case 0:
			q, what = s.By(""), "key"
			if rng.Intn(2) == 0 {
				q = q.From(r.A)
			}
		case 1:
			q, what = s.By("ba"), "ba"
			if rng.Intn(2) == 0 {
				q = q.Eq(r.B)
			}
		case 2:
			q, what = s.By("b"), "b"
			if rng.Intn(2) == 0 {
				q = q.After(r.B).To(r2.B)
			}
		case 3:
			q, what = s.By("text"), "text"
			if rng.Intn(2) == 0 {
				q = q.Prefix(r.Text)
			}
		case 4:
			q, what = s.By("fb"), "fb"
			if rng.Intn(2) == 0 {
				q = q.From(r.F, r.G).Before(r2.F)
			}
		case 5:
			q, what = s.By("fb2"), "fb2"
		}
		if rng.Intn(3) == 0 {
			q, what = q.Where(func(p *paged) bool { return p.G }), what+" where"
		}
		if rng.Intn(3) == 0 {
			n := rng.Intn(3)
			q, what = q.OrderBy(orders[n], orders[(n+rng.Intn(2))%3]), what+" order"
		}
		if rng.Intn(2) == 0 {
			q, what = q.Reverse(), what+" reverse"
		}
		what = fmt.Sprint(i, " ", what)

		all := must2(q.Slice())
		size := 1 + rng.Intn(5)
		var got []paged
		var last *paged
		for {
			if n := must2(q.AfterRecord(last).Count()); n != len(all)-len(got) {
				t.Fatalf("%s: %d are left after %d of %d", what, n, len(got), len(all))
			}
			page := must2(q.AfterRecord(last).Limit(size).Slice())
			if got = append(got, page...); len(page) < size || len(got) > len(all) {
				break
			}
			last = &page[len(page)-1]
		}
		if len(got) != len(all) || len(all) > 0 && !reflect.DeepEqual(got, all) {
			t.Fatalf("%s, pages of %d:\n%v\n%v", what, size, got, all)
		}

		// A record that is not there, also outside the limits: once saved, the
		// ones that follow it must be the same ones.
		if _, err := s.Get(r.A, r.K); err == nil {
			continue
		}
		after := must2(q.AfterRecord(&r).Slice())
		must(t, s.Insert(&r))
		all = must2(q.Slice())
		if at := slices.IndexFunc(all, func(p paged) bool { return p.A == r.A && p.K == r.K }); at >= 0 {
			if all = all[at+1:]; len(all) != len(after) || len(all) > 0 && !reflect.DeepEqual(after, all) {
				t.Fatalf("%s, after %v:\n%v\n%v", what, r, after, all)
			}
		}
		must(t, s.Delete(r.A, r.K))
	}
}

// The record may have been inserted just now, with times that the table does
// not store whole.
func TestAfterRecordNotRead(t *testing.T) {
	type event struct {
		ID int       `goisam:"id,key,serial"`
		At time.Time `goisam:"at,index"`
	}
	s := store[event](t, emptyDB(t), "t")
	at := time.Date(2026, 1, 1, 0, 0, 0, 1999, time.UTC)
	a, b, c := event{At: at}, event{At: at}, event{At: at}
	must(t, s.Insert(&a, &b, &c))
	asc := func(x, y *event) int { return x.At.Compare(y.At) }
	desc := func(x, y *event) int { return y.At.Compare(x.At) }
	for i, q := range []Query[event]{s.By("at"), s.OrderBy(asc), s.OrderBy(desc)} {
		if l := must2(q.AfterRecord(&b).Slice()); len(l) != 1 || l[0].ID != 3 {
			t.Error(i, l)
		}
	}
}

func TestAfterRecordDetails(t *testing.T) {
	s := clientStore(t) // C Girona 30, B Reus 50, A Girona 40, D Vic 30
	anna := must2(s.Get(3))
	q := s.By("city_name").AfterRecord(&anna)
	anna.City = "Z" // the query has its own copy
	if got := names(t, q); got != "CBD" {
		t.Fatal(got)
	}
	if got := names(t, q.AfterRecord(nil)); got != "ACBD" {
		t.Fatal(got)
	}
	// It respects the limits, also those set afterwards.
	carla := must2(s.Get(1))
	if got := names(t, s.By("city_name").AfterRecord(&carla).Eq("Girona")); got != "" {
		t.Fatal(got)
	}
	if got := names(t, s.By("city_name").From("Vic").AfterRecord(&carla)); got != "D" {
		t.Fatal(got)
	}
	if got := names(t, s.By("city_name").After("Girona").AfterRecord(&anna)); got != "" {
		t.Fatal(got) // anna is now in Z, after them all
	}
	anna.City = "Girona" // at the limit, which is left out: so is Carla, who follows
	if got := names(t, s.By("city_name").After("Girona").AfterRecord(&anna)); got != "BD" {
		t.Fatal(got)
	}
	_, err := s.By("nothing").AfterRecord(&carla).Slice()
	wantErr(t, err, ErrNoIndex)
	n, err := s.By("").AfterRecord(&carla).Update(func(c *client) { c.Age = 0 })
	if must(t, err); n != 3 || must2(s.Get(1)).Age != 30 {
		t.Fatal(n)
	}
	n, err = s.OrderBy(Asc(name)).AfterRecord(&carla).Delete()
	if must(t, err); n != 1 || names(t, s.By("")) != "CBA" {
		t.Fatal(n, names(t, s.By("")))
	}
}
