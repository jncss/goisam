package main

import "github.com/jncss/goisam"

type goisamDB struct {
	db       *goisam.DB
	invoices *goisam.Store[Invoice]
}

func openGoisam(path string) (engine, error) {
	db, err := goisam.Open(path, nil)
	if err != nil {
		return nil, err
	}
	s, err := goisam.OpenStore[Invoice](db, "invoices")
	if err != nil {
		db.Close()
		return nil, err
	}
	return &goisamDB{db, s}, nil
}

func (g *goisamDB) Insert(l []Invoice) error {
	ptrs := make([]*Invoice, len(l))
	for i := range l {
		ptrs[i] = &l[i]
	}
	return g.invoices.Insert(ptrs...)
}

func (g *goisamDB) Get(id int64) (Invoice, error) { return g.invoices.Get(id) }

func (g *goisamDB) ByClient(client int64) (int64, error) {
	return goisam.Sum(g.invoices.By("client").Eq(client), func(i *Invoice) int64 { return i.Total })
}

func (g *goisamDB) Scan() (n int, total int64, err error) {
	for inv, err := range g.invoices.All() {
		if err != nil {
			return 0, 0, err
		}
		n++
		total += inv.Total
	}
	return n, total, nil
}

func (g *goisamDB) AddTotal(id, n int64) error {
	return g.invoices.Modify(func(i *Invoice) { i.Total += n }, id)
}

func (g *goisamDB) Close() error { return g.db.Close() }
