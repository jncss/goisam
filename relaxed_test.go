package goisam

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// With SyncEvery everything works the same, and Sync and Close save it all.
func TestSyncEvery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	db, err := Open(path, &Options{SyncEvery: time.Millisecond})
	must(t, err)
	s := store[benchClient](t, db, "clients")
	const workers, each = 4, 150
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range each {
				c := benchClient{Name: fmt.Sprint(w, "-", i), City: fmt.Sprint("City ", i%7)}
				if err := s.Insert(&c); err != nil {
					t.Error(err)
					return
				}
				c.Age++
				if err := s.Update(&c); err != nil {
					t.Error(err)
				}
				switch i % 50 {
				case 0:
					if err := s.Delete(c.ID); err != nil {
						t.Error(err)
					}
				case 20:
					if err := db.Sync(); err != nil {
						t.Error(err)
					}
				case 40:
					if err := db.Check(); err != nil {
						t.Error(err)
					}
				}
			}
		}()
	}
	wg.Wait()
	want := dumpText(t, db)
	must(t, db.Update(func(tx *Tx) error { return db.Sync() })) // it does not wait for this Update
	must(t, db.Close())

	db, err = Open(path, nil)
	must(t, err)
	defer db.Close()
	must(t, db.Check())
	if dumpText(t, db) != want {
		t.Error("Close has not saved everything")
	}
	if n, err := OpenStore[benchClient](db, "clients"); err != nil {
		t.Error(err)
	} else if k, err := n.By("").Count(); err != nil || k != workers*(each-3) {
		t.Error(k, err)
	}
	_, err = Open(filepath.Join(t.TempDir(), "x.db"), &Options{SyncEvery: 1, Shared: true})
	if err == nil {
		t.Error("it cannot go with Shared")
	}
	m, err := OpenMemory(&Options{SyncEvery: time.Second}) // in memory it changes nothing
	must(t, err)
	must(t, m.Sync())
	must(t, m.Close())
}
