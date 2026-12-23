package goisam

import (
	"bytes"
	"errors"
	"fmt"
	"os"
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

func TestRestoreMemory(t *testing.T) {
	db, path := newDB(t)
	for i := range 300 {
		must(t, insert(db, fmt.Sprint("n", i)))
	}
	dir := t.TempDir()
	backup, err := db.Backup(dir, nil)
	must(t, err)
	plain := filepath.Join(dir, "plain.db")
	must(t, db.CopyTo(plain))
	dump := func(db *DB) string {
		t.Helper()
		var b strings.Builder
		must(t, db.Dump(&b))
		return b.String()
	}
	want := dump(db)

	for _, from := range []string{backup, plain} {
		before, err := os.ReadFile(from)
		must(t, err)
		m, err := RestoreMemory(from, nil)
		must(t, err)
		if dump(m) != want {
			t.Errorf("%s: the data is not the same", from)
		}
		// It can be written to, and the backup does not change.
		for i := range 300 {
			must(t, insert(m, fmt.Sprint("new", i)))
		}
		must(t, m.Check())
		copied := filepath.Join(dir, "of-"+filepath.Base(from))
		must(t, m.CopyTo(copied))
		if dumpOf(t, copied) != dump(m) {
			t.Error("the copy of the one in memory is not the same")
		}
		must(t, m.Close())
		if after, err := os.ReadFile(from); err != nil || !bytes.Equal(after, before) {
			t.Errorf("%s has changed, %v", from, err)
		}
	}
	if dump(db) != want {
		t.Error("the original database has changed")
	}

	_, err = RestoreMemory(filepath.Join(dir, "none.gz"), nil)
	wantErr(t, err, os.ErrNotExist)
	for _, o := range []*Options{{Shared: true}, {ReadOnly: true}, {MustExist: true}} {
		if _, err := RestoreMemory(backup, o); err == nil {
			t.Errorf("%+v is accepted", *o)
		}
	}

	// Damaged ones, wherever they are cut or changed.
	damaged := filepath.Join(dir, "damaged")
	for _, from := range []string{backup, plain} {
		good, err := os.ReadFile(from)
		must(t, err)
		for _, n := range []int{0, 1, 10, 100, len(good) / 10, len(good) / 2, len(good) - 1} {
			must(t, os.WriteFile(damaged, good[:n], 0o600))
			_, err := RestoreMemory(damaged, nil)
			wantErr(t, err, ErrCorrupt)
		}
		last := len(good) - 6
		if from == plain {
			last -= 512 // the last page is free: nothing is damaged there
		}
		for _, at := range []int{len(good) / 3, len(good) * 2 / 3, last} {
			bad := bytes.Clone(good)
			bad[at] ^= 0x55
			must(t, os.WriteFile(damaged, bad, 0o600))
			_, err := RestoreMemory(damaged, nil)
			wantErr(t, err, ErrCorrupt)
		}
	}
	damageIndex(t, db) // the pages are good, but not what they say
	must(t, db.Close())
	_, err = RestoreMemory(path, nil)
	wantErr(t, err, ErrCorrupt)
}

// Backups of format 3 are converted, and the page size is theirs.
func TestRestoreMemoryOld(t *testing.T) {
	want := dumpOfOld(t)
	for _, from := range []string{"testdata/v0.9.0.goisam", "testdata/v0.9.0.goisam.gz"} {
		db, err := RestoreMemory(from, nil)
		must(t, err)
		var b strings.Builder
		must(t, db.Dump(&b))
		if b.String() != want {
			t.Errorf("%s: the data is not that of Upgrade", from)
		}
		if st := db.Stats(); st.Format != 4 || st.PageSize != 512 {
			t.Errorf("%s: %+v", from, st)
		}
		people, err := OpenStore[fmtPerson](db, "people")
		must(t, err)
		_, err = people.By("").Limit(1).Slice()
		must(t, errors.Join(err, db.Check(), db.Close()))
	}
}

func dumpOfOld(t *testing.T) string {
	path := filepath.Join(t.TempDir(), "new.db")
	must(t, Upgrade(oldFile(t), path))
	return dumpOf(t, path)
}

func TestDBLoad(t *testing.T) {
	s := joinShop(t) // with references
	var b strings.Builder
	must(t, s.Clients.db.Dump(&b))
	text := b.String()

	db, err := OpenMemory(nil)
	must(t, err)
	defer db.Close()
	st, err := db.Load(strings.NewReader(text))
	if must(t, err); st.Tables != 4 || st.Records != 11 {
		t.Errorf("loaded %+v", st)
	}
	dump := func() string {
		var b strings.Builder
		must(t, errors.Join(db.Dump(&b), db.Check()))
		return b.String()
	}
	if dump() != text {
		t.Error("what was loaded is not the same")
	}
	shop, err := OpenAll[jShop](db)
	must(t, err)
	wantErr(t, shop.Clients.Delete(1), ErrInUse) // the references are there

	// Nothing is loaded if anything fails, and the Stores already open go on.
	cut := text[:strings.LastIndex(strings.TrimSpace(text), "\n")+1]
	for _, bad := range []string{text, cut, "", "\n", "nonsense"} {
		st, err := db.Load(strings.NewReader(bad))
		if err == nil || st != (LoadStats{}) {
			t.Errorf("loading %.20q gives %+v, %v", bad, st, err)
		}
	}
	_, err = db.Load(strings.NewReader(text))
	wantErr(t, err, ErrDuplicate)
	must(t, db.Update(func(*Tx) error {
		_, err := db.Load(strings.NewReader(text))
		wantErr(t, err, ErrNeedWith)
		return nil
	}))
	if dump() != text {
		t.Error("something was left of a failed Load")
	}

	// It adds to the tables that are there, with a reader open meanwhile.
	header, _, _ := strings.Cut(text[strings.Index(text, `{"table":"products"`):], "\n")
	must(t, db.View(func(tx *Tx) error {
		_, err := db.Load(strings.NewReader(header + "\n" + `{"code":"z"}`))
		must(t, err)
		ok, err := shop.Products.With(tx).Exists("z")
		if must(t, err); ok {
			t.Error("the View sees what was loaded later")
		}
		return nil
	}))
	if ok, err := shop.Products.Exists("z"); err != nil || !ok {
		t.Errorf("the record loaded is not there: %v", err)
	}
	must(t, shop.Products.Insert(&jProduct{"zz"}))
	must(t, db.Check())
}
