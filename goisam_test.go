package goisam

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jncss/goisam/btree"
)

func people() Def {
	return Def{
		Name: "persones",
		Fields: []Field{
			{Name: "id", Kind: Int64, Serial: true},
			{Name: "nom", Kind: String},
			{Name: "ciutat", Kind: String, Nullable: true},
		},
		Key:     []KeyField{{Name: "id"}},
		Indexes: []Index{{Name: "ciutat", Fields: []KeyField{{Name: "ciutat"}}}},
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
		t.Fatalf("esperava %q, rebut %v", want, got)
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
		tb, err := tx.Table("persones")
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
		tb, err := tx.Table("persones")
		if err != nil {
			return err
		}
		c, err := tb.Cursor("ciutat")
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
		t.Fatal("mida de pàgina incorrecta")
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
		t.Fatalf("la mida de pàgina és la del fitxer: %+v", st)
	}
	must(t, db.Close())
	must(t, os.WriteFile(path, []byte("això no és una base de dades"), 0o600))
	_, err = Open(path, nil)
	wantErr(t, err, ErrCorrupt)
}

func TestUpdateCommitsOrDiscards(t *testing.T) {
	db, path := newDB(t)
	must(t, insert(db, "Anna"))
	boom := errors.New("boom")
	wantErr(t, db.Update(func(tx *Tx) error {
		tb, _ := tx.Table("persones")
		must(t, tb.Insert(nil, "Z", nil))
		return boom
	}), boom)
	func() {
		defer func() { recover() }()
		db.Update(func(tx *Tx) error {
			tb, _ := tx.Table("persones")
			must(t, tb.Insert(nil, "Z", nil))
			panic("boom")
		})
	}()
	must(t, insert(db, "Bernat")) // el panic ha alliberat la transacció
	wantErr(t, db.View(func(tx *Tx) error { return tx.DropTable("persones") }), ErrReadOnly)
	var leaked *Table
	must(t, db.View(func(tx *Tx) error {
		names, err := tx.Tables()
		if len(names) != 1 {
			t.Fatal(names)
		}
		leaked, _ = tx.Table("persones")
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
		t.Fatalf("%d registres", n)
	}
}

// Qualsevol byte malmès en una pàgina en ús s'ha de detectar i donar ErrCorrupt.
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
		t.Fatalf("detectades %d de %d pàgines (%d lliures)", detected, st.NumPages-2, free)
	}
}

func TestCheckDetectsLeak(t *testing.T) {
	db, _ := newDB(t)
	w, err := db.p.BeginWrite()
	must(t, err)
	_, _, err = w.Alloc() // ningú no l'apunta
	must(t, err)
	must(t, w.Commit())
	wantErr(t, db.Check(), ErrCorrupt)
}

func TestCheckDetectsSharedPages(t *testing.T) {
	db, _ := newDB(t)
	must(t, insert(db, "Anna"))
	w, err := db.p.BeginWrite()
	must(t, err)
	// Una segona taula amb les arrels de la primera.
	cat := btree.Edit(w, w.Root())
	def, _, err := cat.Get([]byte("persones"))
	must(t, err)
	must(t, cat.Put([]byte("impostor"), bytes.Replace(def, []byte("persones"), []byte("impostor"), 1)))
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
					t.Errorf("de %d a %d registres", last, n)
				}
				last = n
			}
		}()
	}
	wg.Wait()
	if n := count(t, db); n != writers*each {
		t.Fatalf("%d registres", n)
	}
	must(t, db.Check())
}
