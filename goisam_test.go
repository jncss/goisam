package goisam

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jncss/goisam/internal/btree"
	"github.com/jncss/goisam/internal/pager"
)

func people() Def {
	return Def{
		Name: "people",
		Fields: []Field{
			{Name: "id", Kind: Int64, Serial: true},
			{Name: "name", Kind: String},
			{Name: "city", Kind: String, Nullable: true},
		},
		Key:     []KeyField{{Name: "id"}},
		Indexes: []Index{{Name: "city", Fields: []KeyField{{Name: "city"}}}},
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t testing.TB, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("expected %q, got %v", want, got)
	}
}

func newDB(t testing.TB) (*DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := Open(path, &Options{PageSize: 512})
	must(t, err)
	t.Cleanup(func() { db.Close() })
	must(t, db.Update(func(tx *Tx) error {
		_, err := tx.CreateTable(people())
		return err
	}))
	return db, path
}

func insert(db *DB, name string) error {
	return db.Update(func(tx *Tx) error {
		tb, err := tx.Table("people")
		if err != nil {
			return err
		}
		return tb.Insert(nil, name, "Vic")
	})
}

func count(t testing.TB, db *DB) int {
	t.Helper()
	n := 0
	must(t, db.View(func(tx *Tx) error {
		tb, err := tx.Table("people")
		if err != nil {
			return err
		}
		c, err := tb.Cursor("city")
		if err != nil {
			return err
		}
		for ok := c.First(); ok; ok = c.Next() {
			n++
		}
		return c.Err()
	}))
	return n
}

func TestOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	_, err := Open(path, &Options{MustExist: true})
	wantErr(t, err, os.ErrNotExist)
	_, err = Open(path, &Options{PageSize: 1000})
	if err == nil {
		t.Fatal("wrong page size")
	}
	db, err := Open(path, nil)
	must(t, err)
	_, err = Open(path, nil)
	wantErr(t, err, ErrLocked)
	must(t, db.Close())
	wantErr(t, db.Update(func(*Tx) error { return nil }), ErrClosed)
	wantErr(t, db.View(func(*Tx) error { return nil }), ErrClosed)
	wantErr(t, db.Check(), ErrClosed)
	db, err = Open(path, &Options{MustExist: true, PageSize: 512})
	must(t, err)
	if st := db.Stats(); st.PageSize != 4096 {
		t.Fatalf("the page size is that of the file: %+v", st)
	}
	must(t, db.Close())
	must(t, os.WriteFile(path, []byte("this is not a database"), 0o600))
	_, err = Open(path, nil)
	wantErr(t, err, ErrCorrupt)
}

func TestUpdateCommitsOrDiscards(t *testing.T) {
	db, path := newDB(t)
	must(t, insert(db, "Anna"))
	boom := errors.New("boom")
	wantErr(t, db.Update(func(tx *Tx) error {
		tb, _ := tx.Table("people")
		must(t, tb.Insert(nil, "Z", nil))
		return boom
	}), boom)
	func() {
		defer func() { recover() }()
		db.Update(func(tx *Tx) error {
			tb, _ := tx.Table("people")
			must(t, tb.Insert(nil, "Z", nil))
			panic("boom")
		})
	}()
	must(t, insert(db, "Bernat")) // the panic released the transaction
	wantErr(t, db.View(func(tx *Tx) error { return tx.DropTable("people") }), ErrReadOnly)
	var leaked *Table
	must(t, db.View(func(tx *Tx) error {
		names, err := tx.Tables()
		if len(names) != 1 {
			t.Fatal(names)
		}
		leaked, _ = tx.Table("people")
		return err
	}))
	_, err := leaked.Get(1)
	wantErr(t, err, ErrTxDone)
	must(t, db.Check())
	must(t, db.Close())
	db, err = Open(path, nil)
	must(t, err)
	defer db.Close()
	if n := count(t, db); n != 2 {
		t.Fatalf("%d records", n)
	}
}

// Any damaged byte in a page in use must be detected and give ErrCorrupt.
func TestCheckDetectsDamage(t *testing.T) {
	db, path := newDB(t)
	for range 20 {
		must(t, insert(db, "Anna"))
	}
	st := db.Stats()
	must(t, db.Close())
	good, err := os.ReadFile(path)
	must(t, err)
	detected := 0
	for pg := 2; pg < int(st.NumPages); pg++ {
		bad := append([]byte{}, good...)
		bad[pg*512+300] ^= 1
		must(t, os.WriteFile(path, bad, 0o600))
		db, err := Open(path, nil)
		if err == nil {
			err = db.Check()
			db.Close()
		}
		if err != nil {
			wantErr(t, err, ErrCorrupt)
			detected++
		}
	}
	if free := st.FreePages + st.PendingPages; detected != int(st.NumPages)-2-free {
		t.Fatalf("detected %d of %d pages (%d free)", detected, st.NumPages-2, free)
	}
}

func TestCheckDetectsLeak(t *testing.T) {
	db, _ := newDB(t)
	w, err := db.p.BeginWrite()
	must(t, err)
	_, _, err = w.Alloc() // nobody points to it
	must(t, err)
	must(t, w.Commit())
	wantErr(t, db.Check(), ErrCorrupt)
}

func TestCheckDetectsSharedPages(t *testing.T) {
	db, _ := newDB(t)
	must(t, insert(db, "Anna"))
	w, err := db.p.BeginWrite()
	must(t, err)
	// A second table with the roots of the first one.
	cat := btree.Edit(w, w.Root())
	def, _, err := cat.Get([]byte("people"))
	must(t, err)
	must(t, cat.Put([]byte("impostor"), bytes.Replace(def, []byte("people"), []byte("impostor"), 1)))
	must(t, w.SetRoot(cat.Root()))
	must(t, w.Commit())
	wantErr(t, db.Check(), ErrCorrupt)
}

func TestConcurrentUse(t *testing.T) {
	db, _ := newDB(t)
	const writers, each = 4, 50
	var wg sync.WaitGroup
	for range writers {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range each {
				if err := insert(db, "Anna"); err != nil {
					t.Error(err)
				}
			}
		}()
		go func() {
			defer wg.Done()
			last := 0
			for range each {
				if err := db.Check(); err != nil {
					t.Error(err)
				}
				n := count(t, db)
				if n < last {
					t.Errorf("from %d to %d records", last, n)
				}
				last = n
			}
		}()
	}
	wg.Wait()
	if n := count(t, db); n != writers*each {
		t.Fatalf("%d records", n)
	}
	must(t, db.Check())
}

// ErrCorrupt also matches the errors that come out within a transaction, before
// View or Update return them, whichever layer detects the damage.
func TestCorruptWithinTransaction(t *testing.T) {
	db, path := newDB(t)
	for range 20 {
		must(t, insert(db, "Anna"))
	}
	st := db.Stats()
	must(t, db.Close())
	good, err := os.ReadFile(path)
	must(t, err)
	seen := 0
	for pg := 2; pg < int(st.NumPages); pg++ {
		for _, at := range []int{300, 12} { // the checksum of the page, and what it says
			bad := append([]byte{}, good...)
			bad[pg*512+at] ^= 1
			if at == 12 {
				fixChecksum(pager.PageID(pg), bad[pg*512:][:512])
			}
			must(t, os.WriteFile(path, bad, 0o600))
			db, err := Open(path, nil)
			if err != nil {
				continue // the damage is seen before any transaction
			}
			var inside error
			db.View(func(tx *Tx) error {
				tb, err := tx.Table("people")
				for id := int64(1); err == nil && id <= 20; id++ {
					_, err = tb.Get(id)
				}
				inside = err
				return nil
			})
			db.Close()
			if inside != nil {
				seen++
				if !errors.Is(inside, ErrCorrupt) {
					t.Errorf("page %d, byte %d: %v is not ErrCorrupt", pg, at, inside)
				}
			}
		}
	}
	if seen == 0 {
		t.Fatal("no damage was seen within a transaction")
	}
}

func TestMaxName(t *testing.T) {
	db := emptyDB(t)
	create := func(n int) error {
		name := strings.Repeat("x", n)
		return db.Update(func(tx *Tx) error {
			_, err := tx.CreateTable(Def{Name: name, Fields: []Field{{Name: name, Kind: Int64}}, Key: []KeyField{{Name: name}}})
			return err
		})
	}
	must(t, create(MaxName))
	wantErr(t, create(MaxName+1), ErrSchema)
}
