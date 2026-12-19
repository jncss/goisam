package goisam

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// An Update much larger than TxPages, with reads in between, discarded or not.
func TestUpdateLargerThanTxPages(t *testing.T) {
	type parent struct {
		ID   int64  `goisam:"id,key,serial"`
		Name string `goisam:"name,unique"`
	}
	type child struct {
		Parent int64  `goisam:"parent,key:1,ref=parents:cascade"`
		N      int64  `goisam:"n,key:2"`
		Text   string `goisam:"text,index"`
	}
	type children struct {
		Tables[children]
		Parents  *Store[parent] `goisam:"parents"`
		Children *Store[child]  `goisam:"children"`
	}
	path := filepath.Join(t.TempDir(), "x.db")
	db, err := Open(path, &Options{PageSize: 512, TxPages: 20, CachePages: 10, NoSync: true})
	must(t, err)
	defer db.Close()
	s, err := OpenAll[children](db)
	must(t, err)

	const n = 1500
	fail := errors.New("no")
	count := func(want int) {
		t.Helper()
		must(t, db.Check())
		a, err := s.Parents.By("").Count()
		must(t, err)
		b, err := s.Children.By("text").Count()
		must(t, err)
		if a != want || b != 3*want {
			t.Fatalf("%d parents and %d children, want %d", a, b, want)
		}
	}
	load := func(end error) error {
		return s.Update(func(s *children) error {
			for i := range n {
				p := &parent{Name: fmt.Sprint(rand.Int63())}
				must(t, s.Parents.Insert(p))
				for j := range int64(3) {
					must(t, s.Children.Insert(&child{p.ID, j, fmt.Sprint(rand.Int63())}))
				}
				if i%10 == 0 {
					if got, err := s.Parents.By("name").Eq(p.Name).First(); err != nil || got != *p {
						t.Fatalf("%+v, %v", got, err)
					}
				}
			}
			// It is not committed yet, but it has already been writing pages.
			if fi, err := os.Stat(path); err != nil || fi.Size() < 100*512 {
				t.Fatal("TxPages had no effect", fi.Size(), err)
			}
			return end
		})
	}
	wantErr(t, load(fail), fail)
	count(0)
	if fi, err := os.Stat(path); err != nil || uint64(fi.Size()) != db.Stats().NumPages*512 {
		t.Fatal("the file takes more space than it should", fi.Size(), err)
	}
	must(t, load(nil))
	count(n)
	del := func(end error) error {
		return s.Update(func(s *children) error {
			k, err := s.Parents.By("").To(n / 2).Delete()
			if err == nil && k != n/2 {
				t.Fatalf("%d deleted", k)
			}
			return errors.Join(err, end)
		})
	}
	wantErr(t, del(fail), fail)
	count(n)
	must(t, del(nil))
	count(n / 2)
	must(t, load(nil)) // reusing the space
	count(n/2 + n)
}
