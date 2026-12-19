package goisam

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// Un Update molt més gran que TxPages, amb lectures pel mig, i descartat o no.
func TestUpdateLargerThanTxPages(t *testing.T) {
	type pare struct {
		ID  int64  `goisam:"id,key,serial"`
		Nom string `goisam:"nom,unique"`
	}
	type fill struct {
		Pare int64  `goisam:"pare,key:1,ref=pares:cascade"`
		N    int64  `goisam:"n,key:2"`
		Text string `goisam:"text,index"`
	}
	type fills struct {
		Tables[fills]
		Pares *Store[pare] `goisam:"pares"`
		Fills *Store[fill] `goisam:"fills"`
	}
	path := filepath.Join(t.TempDir(), "x.db")
	db, err := Open(path, &Options{PageSize: 512, TxPages: 20, CachePages: 10, NoSync: true})
	must(t, err)
	defer db.Close()
	s, err := OpenAll[fills](db)
	must(t, err)

	const n = 1500
	fail := errors.New("no")
	count := func(want int) {
		t.Helper()
		must(t, db.Check())
		a, err := s.Pares.By("").Count()
		must(t, err)
		b, err := s.Fills.By("text").Count()
		must(t, err)
		if a != want || b != 3*want {
			t.Fatalf("%d pares i %d fills, volia %d", a, b, want)
		}
	}
	load := func(end error) error {
		return s.Update(func(s *fills) error {
			for i := range n {
				p := &pare{Nom: fmt.Sprint(rand.Int63())}
				must(t, s.Pares.Insert(p))
				for j := range int64(3) {
					must(t, s.Fills.Insert(&fill{p.ID, j, fmt.Sprint(rand.Int63())}))
				}
				if i%10 == 0 {
					if got, err := s.Pares.By("nom").Eq(p.Nom).First(); err != nil || got != *p {
						t.Fatalf("%+v, %v", got, err)
					}
				}
			}
			// Encara no s'ha confirmat, però ja ha anat escrivint pàgines.
			if fi, err := os.Stat(path); err != nil || fi.Size() < 100*512 {
				t.Fatal("TxPages no ha tingut efecte", fi.Size(), err)
			}
			return end
		})
	}
	wantErr(t, load(fail), fail)
	count(0)
	if fi, err := os.Stat(path); err != nil || uint64(fi.Size()) != db.Stats().NumPages*512 {
		t.Fatal("el fitxer ocupa més del que toca", fi.Size(), err)
	}
	must(t, load(nil))
	count(n)
	del := func(end error) error {
		return s.Update(func(s *fills) error {
			k, err := s.Pares.By("").To(n / 2).Delete()
			if err == nil && k != n/2 {
				t.Fatalf("%d esborrats", k)
			}
			return errors.Join(err, end)
		})
	}
	wantErr(t, del(fail), fail)
	count(n)
	must(t, del(nil))
	count(n / 2)
	must(t, load(nil)) // reutilitzant l'espai
	count(n/2 + n)
}
