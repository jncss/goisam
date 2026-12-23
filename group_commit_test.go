package goisam

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

// Many goroutines write at once, waiting for the disk: each one finds what it
// has just saved, none is lost or repeated, and everything is there after
// opening the file again.
func TestConcurrentUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := Open(path, nil)
	must(t, err)
	clients := store[client](t, db, "clients")
	must(t, clients.Insert(&client{Name: "counter"}))
	const writers, each = 16, 25
	errGiveUp := errors.New("give up")
	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			for i := range each {
				c := client{Name: fmt.Sprint(w, "-", i), City: "Vic"}
				if err := clients.Insert(&c); err != nil {
					t.Error(err)
					return
				}
				if got, err := clients.Get(c.ID); err != nil || got.Name != c.Name {
					t.Errorf("%d is not there after inserting it: %+v, %v", c.ID, got, err)
				}
				if err := clients.Modify(func(c *client) { c.Age++ }, 1); err != nil {
					t.Error(err)
				}
				if err := db.Update(func(tx *Tx) error {
					if err := clients.With(tx).Delete(c.ID); err != nil {
						return err
					}
					return errGiveUp
				}); err != errGiveUp {
					t.Error(err)
				}
			}
		})
	}
	wg.Go(func() {
		for range 20 {
			if err := db.Check(); err != nil {
				t.Error("checking while they write:", err)
			}
		}
	})
	wg.Wait()
	check := func() {
		t.Helper()
		n, err := clients.By("city_name").Eq("Vic").Count()
		must(t, err)
		c, err := clients.Get(1)
		must(t, err)
		if n != writers*each || c.Age != writers*each {
			t.Errorf("%d records and the counter is %d; they should be %d", n, c.Age, writers*each)
		}
		must(t, db.Check())
	}
	check()
	must(t, db.Close())
	db, err = Open(path, nil)
	must(t, err)
	defer db.Close()
	clients = store[client](t, db, "clients")
	check()
}
