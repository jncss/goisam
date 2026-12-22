package goisam

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestOpenMemory(t *testing.T) {
	dir := t.TempDir()
	db, err := OpenMemory(&Options{FileMode: 0o640})
	must(t, err)
	s := store[client](t, db, "clients")
	for i := range 500 {
		must(t, s.Insert(&client{Name: fmt.Sprint("Name ", i), City: []string{"Girona", "Vic"}[i%2]}))
	}
	failed := errors.New("no")
	wantErr(t, db.Update(func(tx *Tx) error {
		_, err := s.With(tx).By("").Delete()
		must(t, err)
		return failed
	}), failed)
	_, err = s.By("").Limit(100).Delete()
	must(t, err)
	must(t, db.Check())

	// Each one is a different database.
	other, err := OpenMemory(nil)
	must(t, err)
	defer other.Close()
	n, err := store[client](t, other, "clients").By("").Count()
	if must(t, err); n != 0 {
		t.Errorf("another database has %d clients", n)
	}
	// It can be saved to a file in every way.
	want, err := s.By("").Slice()
	must(t, err)
	same := func(path string) {
		t.Helper()
		f, err := Open(path, &Options{MustExist: true, NoSync: true})
		must(t, err)
		defer f.Close()
		must(t, f.Check())
		got, err := store[client](t, f, "clients").By("").Slice()
		if must(t, err); !slices.EqualFunc(got, want, func(a, b client) bool { return a.ID == b.ID && a.Name == b.Name && a.City == b.City }) {
			t.Errorf("%s has %d clients that are not the %d of memory", path, len(got), len(want))
		}
	}
	must(t, db.CopyTo(filepath.Join(dir, "copy.db")))
	same(filepath.Join(dir, "copy.db"))
	backup, err := db.Backup(dir, &BackupOptions{Keep: 1})
	must(t, err)
	if name := filepath.Base(backup); !strings.HasPrefix(name, "memory-") || !strings.HasSuffix(name, ".db.gz") {
		t.Errorf("the backup is called %s", name)
	}
	must(t, Restore(backup, filepath.Join(dir, "restored.db")))
	same(filepath.Join(dir, "restored.db"))
	var dump bytes.Buffer
	must(t, db.Dump(&dump))
	_, err = Load(filepath.Join(dir, "loaded.db"), &dump)
	must(t, err)
	same(filepath.Join(dir, "loaded.db"))

	must(t, db.Close())
	_, err = s.Get(200)
	wantErr(t, err, ErrClosed)

	for _, o := range []*Options{{Shared: true}, {ReadOnly: true}, {MustExist: true}, {PageSize: 1000}} {
		if db, err := OpenMemory(o); err == nil {
			db.Close()
			t.Errorf("%+v is accepted", *o)
		}
	}
}

// Without a cache everything is read from the disk in memory while others write
// to it. The sum never changes.
func TestMemoryConcurrent(t *testing.T) {
	db, err := OpenMemory(&Options{CachePages: -1, PageSize: 512})
	must(t, err)
	defer db.Close()
	s := store[client](t, db, "clients")
	for range 50 {
		must(t, s.Insert(&client{Age: 100}))
	}
	var wg sync.WaitGroup
	for w := range 3 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := range 200 {
				err := db.Update(func(tx *Tx) error {
					s := s.With(tx)
					return errors.Join(
						s.Modify(func(c *client) { c.Age--; c.Name = strings.Repeat("x", i%60) }, (i+w)%50+1),
						s.Modify(func(c *client) { c.Age++ }, (i*7+w)%50+1))
				})
				if err != nil {
					t.Error(err)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			for range 200 {
				sum, err := Sum(s.By("age"), func(c *client) int { return c.Age })
				if err != nil || sum != 5000 {
					t.Errorf("the sum is %d, %v", sum, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	must(t, db.Check())
}
