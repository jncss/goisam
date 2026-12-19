package pager

import (
	"bytes"
	"os"
	"testing"
)

// Amb un lector obert, el fitxer ha de créixer només per les pàgines que el
// lector reté, no per les còpies de la llista de lliures. I si un commit queda a
// mitges, la meta anterior ha de continuar tenint la seva llista intacta.
func TestLongReaderGrowsLinearly(t *testing.T) {
	const commits = 600
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: MinPageSize, NoSync: true})
	root := commitOne(t, p, 1)
	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	first, err := r.Read(root)
	if err != nil {
		t.Fatal(err)
	}
	first = bytes.Clone(first)
	firstRoot := root

	limit := uint64(MetaPages + 2 + commits + 2*(3*commits/p.flCapacity()+2)) // 3 paraules per tram
	for i := range commits {
		prev := root
		tx := mustBegin(t, p)
		if err := tx.Free(root); err != nil {
			t.Fatal(err)
		}
		root = mustAlloc(t, tx, byte(i))
		if err := tx.SetRoot(root); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		s := p.Stats()
		if s.NumPages > limit { // es mira a cada commit per no omplir el disc
			t.Fatalf("commit %d: %d pàgines, màxim %d (%+v)", i, s.NumPages, limit, s)
		}
		if i%20 == 0 {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			b[int(s.TxID%2)*MinPageSize+20] ^= 0xFF // la meta nova no ha arribat al disc
			crash := tmpPath(t)
			if err := os.WriteFile(crash, b, 0o600); err != nil {
				t.Fatal(err)
			}
			q, err := Open(crash, nil)
			if err != nil {
				t.Fatalf("commit %d: %v", i, err)
			}
			if _, got, _ := readRoot(t, q); got != prev {
				t.Fatalf("commit %d: arrel %d, volia %d", i, got, prev)
			}
			q.Close()
		}
	}
	p.cache = newCache(0) // que ho torni a llegir del disc
	if b, err := r.Read(firstRoot); err != nil || !bytes.Equal(b, first) {
		t.Fatalf("el lector ha perdut la seva pàgina (%v)", err)
	}
}
