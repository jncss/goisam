package goisam

import (
	"errors"
	"fmt"
	"iter"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type jClient struct {
	ID   int64  `goisam:"id,key"`
	Name string `goisam:"name"`
	City string `goisam:"city,index"`
}

type jInvoice struct {
	ID     int64  `goisam:"id,key"`
	Client int64  `goisam:"client,index=client_total:1,ref=clients"`
	Agent  *int64 `goisam:"agent,index,ref=clients"`
	Total  int64  `goisam:"total,index=client_total:2:desc"`
}

type jLine struct {
	Invoice int64  `goisam:"invoice,key:1,ref=invoices:cascade"`
	Num     int    `goisam:"num,key:2"`
	Product string `goisam:"product,index:text,index=exact,ref=products"`
}

type jProduct struct {
	Code string `goisam:"code,key"`
}

type jShop struct {
	Tables[jShop]
	Clients  *Store[jClient]  `goisam:"clients"`
	Invoices *Store[jInvoice] `goisam:"invoices"`
	Lines    *Store[jLine]    `goisam:"lines"`
	Products *Store[jProduct] `goisam:"products"`
}

func joinShop(t testing.TB) *jShop {
	t.Helper()
	s, err := OpenAll[jShop](emptyDB(t))
	must(t, err)
	must(t, s.Clients.Insert(&jClient{1, "Anna", "Girona"}, &jClient{2, "Biel", "Vic"}, &jClient{3, "Carla", "Girona"}))
	must(t, s.Products.Insert(&jProduct{"a"}, &jProduct{"A"}))
	must(t, s.Invoices.Insert(&jInvoice{10, 1, ptr(int64(2)), 5}, &jInvoice{11, 2, nil, 7}, &jInvoice{12, 1, nil, 9}))
	must(t, s.Lines.Insert(&jLine{10, 2, "a"}, &jLine{10, 1, "A"}, &jLine{12, 1, "a"}))
	return s
}

// pairs writes the pairs, and fails if there is an error.
func pairs[L, R any](t testing.TB, seq iter.Seq2[Pair[L, R], error], f func(Pair[L, R]) string) string {
	t.Helper()
	var out []string
	for p, err := range seq {
		must(t, err)
		out = append(out, f(p))
	}
	return strings.Join(out, " ")
}

// joinErr returns the error of the walk, which must be all it gives.
func joinErr[P any](t testing.TB, seq iter.Seq2[P, error]) error {
	t.Helper()
	var last error
	n := 0
	for _, err := range seq {
		n, last = n+1, err
	}
	if n != 1 || last == nil {
		t.Fatalf("%d results, the last one with error %v", n, last)
	}
	return last
}

func withClient(p Pair[jInvoice, *jClient]) string {
	if p.Right == nil {
		return fmt.Sprint(p.Left.ID, ":-")
	}
	return fmt.Sprint(p.Left.ID, ":", p.Right.Name)
}

func withInvoices(p Pair[jClient, []jInvoice]) string {
	s := p.Left.Name + ":"
	for _, v := range p.Right {
		s += fmt.Sprint(v.ID, ",")
	}
	return s
}

func TestJoin(t *testing.T) {
	s := joinShop(t)
	for want, got := range map[string]string{
		"10:Anna 11:Biel 12:Anna": pairs(t, Join(s.Invoices.By(""), "client", s.Clients), withClient),
		"10:Biel 11:- 12:-":       pairs(t, Join(s.Invoices.By(""), "agent", s.Clients), withClient),
		"12:Anna 11:Biel": pairs(t, Join(s.Invoices.OrderBy(Desc(func(v *jInvoice) int64 { return v.Total })).Limit(2),
			"client", s.Clients), withClient),
		"12:Anna": pairs(t, Join(s.Invoices.Where(func(v *jInvoice) bool { return v.Total > 8 }), "client", s.Clients), withClient),
		"":        pairs(t, Join(s.Invoices.By("").Eq(99), "client", s.Clients), withClient),
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}

	// Each pair has its own copy.
	for p, err := range Join(s.Invoices.By(""), "client", s.Clients) {
		must(t, err)
		if p.Left.ID == 12 && p.Right.Name != "Anna" {
			t.Fatal(p.Right.Name)
		}
		p.Right.Name = "changed"
	}
}

func TestJoinMany(t *testing.T) {
	s := joinShop(t)
	for want, got := range map[string]string{
		// In the order of client_total: the largest first.
		"Anna:12,10, Biel:11, Carla:": pairs(t, JoinMany(s.Clients.By(""), s.Invoices, "client"), withInvoices),
		"Anna: Biel:10, Carla:":       pairs(t, JoinMany(s.Clients.By(""), s.Invoices, "agent"), withInvoices),
		"Carla: Anna:12,10,":          pairs(t, JoinMany(s.Clients.By("city").Eq("Girona").Reverse(), s.Invoices, "client"), withInvoices),
		// By the primary key.
		"10:12 11: 12:1": pairs(t, JoinMany(s.Invoices.By(""), s.Lines, "invoice"), func(p Pair[jInvoice, []jLine]) string {
			out := fmt.Sprint(p.Left.ID, ":")
			for _, l := range p.Right {
				out += fmt.Sprint(l.Num)
			}
			return out
		}),
		// The text index comes first, but it would mix a and A.
		"A1 a2": pairs(t, JoinMany(s.Products.By(""), s.Lines, "product"), func(p Pair[jProduct, []jLine]) string {
			return fmt.Sprint(p.Left.Code, len(p.Right))
		}),
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestJoinSameTable(t *testing.T) {
	db := emptyDB(t)
	e, err := OpenAll[company](db)
	must(t, err)
	must(t, e.Depts.Insert(&dept{Code: "X"}))
	must(t, e.People.Insert(&person{Name: "Anna", Dept: "X"}))
	must(t, e.People.Insert(&person{Name: "Biel", Dept: "X", Boss: ptr(int64(1))}, &person{Name: "Carla", Dept: "X", Boss: ptr(int64(1))}))
	got := pairs(t, Join(e.People.By(""), "boss", e.People), func(p Pair[person, *person]) string {
		if p.Right == nil {
			return p.Left.Name
		}
		return p.Left.Name + "<" + p.Right.Name
	})
	if got != "Anna Biel<Anna Carla<Anna" {
		t.Error(got)
	}
	got = pairs(t, JoinMany(e.People.By(""), e.People, "boss"), func(p Pair[person, []person]) string {
		return fmt.Sprint(p.Left.Name, len(p.Right))
	})
	if got != "Anna2 Biel0 Carla0" {
		t.Error(got)
	}
}

func TestJoinErrors(t *testing.T) {
	s := joinShop(t)
	for want, err := range map[string]error{
		`no field "nothing"`:             joinErr(t, Join(s.Invoices.By(""), "nothing", s.Clients)),
		`"total" of goisam.jInvoice`:     joinErr(t, Join(s.Invoices.By(""), "total", s.Clients)),
		`does not have ref=products`:     joinErr(t, Join(s.Invoices.By(""), "client", s.Products)),
		`no field "other"`:               joinErr(t, JoinMany(s.Clients.By(""), s.Invoices, "other")),
		`"invoice" of goisam.jLine does`: joinErr(t, JoinMany(s.Clients.By(""), s.Lines, "invoice")),
	} {
		wantErr(t, err, ErrSchema)
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	wantErr(t, joinErr(t, Join(s.Invoices.By("none"), "client", s.Clients)), ErrNoIndex)
	wantErr(t, joinErr(t, Join(s.Invoices.By(""), "client", joinShop(t).Clients)), ErrNeedWith)

	// A program without the ref in its struct removes it, and then leaves an
	// invoice without its client.
	type invoice struct {
		ID     int64  `goisam:"id,key"`
		Client int64  `goisam:"client,index=client_total:1"`
		Agent  *int64 `goisam:"agent,index"`
		Total  int64  `goisam:"total,index=client_total:2:desc"`
	}
	old, err := OpenStore[invoice](s.Clients.db, "invoices")
	must(t, err)
	must(t, old.Update(&invoice{ID: 11, Client: 99}))
	var ids []int64
	err = nil
	for p, e := range Join(s.Invoices.By(""), "client", s.Clients) {
		if err = e; err == nil {
			ids = append(ids, p.Left.ID)
		}
	}
	wantErr(t, err, ErrNotFound)
	if !slices.Equal(ids, []int64{10}) {
		t.Error(ids)
	}
}

func TestJoinTransactions(t *testing.T) {
	s := joinShop(t)
	db := s.Clients.db

	// Within an Update it sees its changes, and one With is enough.
	undo := errors.New("undo")
	wantErr(t, db.Update(func(tx *Tx) error {
		clients, invoices := s.Clients.With(tx), s.Invoices.With(tx)
		must(t, clients.Modify(func(c *jClient) { c.Name = "New" }, 1))
		for _, seq := range []iter.Seq2[Pair[jInvoice, *jClient], error]{
			Join(invoices.By("").Limit(1), "client", clients),
			Join(invoices.By("").Limit(1), "client", s.Clients),
			Join(s.Invoices.By("").Limit(1), "client", clients),
		} {
			if got := pairs(t, seq, withClient); got != "10:New" {
				t.Error(got)
			}
		}
		wantErr(t, joinErr(t, Join(s.Invoices.By(""), "client", s.Clients)), ErrNeedWith)
		return undo
	}), undo)

	must(t, db.View(func(a *Tx) error {
		return db.View(func(b *Tx) error {
			wantErr(t, joinErr(t, Join(s.Invoices.With(a).By(""), "client", s.Clients.With(b))), ErrNeedWith)
			return nil
		})
	}))

	// Outside, it sees both tables as they were at the start.
	got := pairs(t, Join(s.Invoices.By(""), "client", s.Clients), func(p Pair[jInvoice, *jClient]) string {
		must(t, s.Clients.Modify(func(c *jClient) { c.Name += "+" }, 1))
		return withClient(p)
	})
	if got != "10:Anna 11:Biel 12:Anna" {
		t.Error(got)
	}

	// Leaving the loop halfway ends the transaction: the next walk is up to date.
	for range 2 {
		for p, err := range JoinMany(s.Clients.By(""), s.Invoices, "client") {
			must(t, err)
			if p.Left.Name != "Anna+++" {
				t.Fatal(p.Left.Name)
			}
			break
		}
	}
	must(t, db.Check())
}

// Both directions must give the same as two nested loops.
func TestJoinModel(t *testing.T) {
	s, err := OpenAll[jShop](emptyDB(t))
	must(t, err)
	rng := rand.New(rand.NewSource(1))
	for i := range int64(30) {
		must(t, s.Clients.Insert(&jClient{ID: i, City: fmt.Sprint(rng.Intn(4))}))
	}
	for i := range int64(300) {
		v := jInvoice{ID: i, Client: rng.Int63n(30), Total: rng.Int63n(20)}
		if rng.Intn(2) == 0 {
			v.Agent = ptr(rng.Int63n(30))
		}
		must(t, s.Invoices.Insert(&v))
	}
	clients, err := s.Clients.By("").Slice()
	must(t, err)
	for _, index := range []string{"", "client_total", "agent"} {
		q := s.Invoices.By(index).Reverse().Limit(200)
		invoices, err := q.Slice()
		must(t, err)
		for _, ref := range []string{"client", "agent"} {
			i := 0
			for p, err := range Join(q, ref, s.Clients) {
				must(t, err)
				key := &p.Left.Client
				if ref == "agent" {
					key = p.Left.Agent
				}
				if !reflect.DeepEqual(p.Left, invoices[i]) || (key == nil) != (p.Right == nil) || key != nil && *p.Right != clients[*key] {
					t.Fatal(index, ref, i, p)
				}
				i++
			}
			if i != len(invoices) {
				t.Fatal(i, len(invoices))
			}
		}
	}
	i := 0
	for p, err := range JoinMany(s.Clients.By(""), s.Invoices, "client") {
		must(t, err)
		want, err := s.Invoices.OrderBy(Desc(func(v *jInvoice) int64 { return v.Total })).
			Where(func(v *jInvoice) bool { return v.Client == p.Left.ID }).Slice()
		must(t, err)
		if p.Left != clients[i] || !reflect.DeepEqual(p.Right, want) {
			t.Fatal(i, p, want)
		}
		i++
	}
	if i != len(clients) {
		t.Fatal(i)
	}
}

func BenchmarkJoin(b *testing.B) {
	s, err := OpenAll[jShop](emptyDB(b))
	must(b, err)
	must(b, s.Update(func(s *jShop) error {
		for i := range int64(10) {
			must(b, s.Clients.Insert(&jClient{ID: i, Name: "Anna"}))
		}
		for i := range int64(1000) {
			must(b, s.Invoices.Insert(&jInvoice{ID: i, Client: i % 10}))
		}
		return nil
	}))
	b.Run("alone", func(b *testing.B) {
		for range b.N {
			for _, err := range s.Invoices.All() {
				must(b, err)
			}
		}
	})
	b.Run("joined", func(b *testing.B) {
		for range b.N {
			for _, err := range Join(s.Invoices.By(""), "client", s.Clients) {
				must(b, err)
			}
		}
	})
}
