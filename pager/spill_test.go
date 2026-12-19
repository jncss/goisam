package pager

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type failDisk struct {
	disk
	fail bool
}

func (d *failDisk) WriteAt(b []byte, off int64) (int, error) {
	if d.fail {
		return 0, errIO
	}
	return d.disk.WriteAt(b, off)
}

func spillPager(t *testing.T, txPages int) (*Pager, *failDisk) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "p.db")
	mustCreate(t, path, &Options{PageSize: 512}).Close()
	var d *failDisk
	p, err := Open(path, &Options{TxPages: txPages, wrap: func(x disk) disk { d = &failDisk{disk: x}; return d }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, d
}

func TestSpill(t *testing.T) {
	p, _ := spillPager(t, 2)
	tx := mustBegin(t, p)
	defer tx.Rollback()
	a, b := mustAlloc(t, tx, 1), mustAlloc(t, tx, 2)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(tx.Spill())
	if !tx.IsDirty(a) || !tx.IsDirty(b) {
		t.Fatal("encara hi cabien")
	}
	c := mustAlloc(t, tx, 3)
	check(tx.Spill())
	if len(tx.dirty) != 0 || tx.IsDirty(a) || tx.IsDirty(b) || tx.IsDirty(c) {
		t.Fatal("no s'han escrit totes")
	}
	for id, v := range map[PageID]byte{a: 1, b: 2, c: 3} {
		p.cache.clear()
		got, err := tx.Read(id)
		check(err)
		if !bytes.Equal(got[PageHeader:], filled(len(got)-PageHeader, v)) {
			t.Fatalf("pàgina %d incorrecta", id)
		}
	}

	// Una pàgina ja escrita i alliberada es reutilitza dins la mateixa transacció.
	check(tx.Free(b))
	if err := tx.Free(b); !errors.Is(err, ErrDoubleFree) {
		t.Fatal(err)
	}
	if again := mustAlloc(t, tx, 4); again != b || !tx.IsDirty(b) {
		t.Fatalf("s'ha donat la pàgina %d i no la %d", again, b)
	}
	check(tx.SetRoot(a))
	check(tx.Commit())
	if st := p.Stats(); st.FreePages+st.PendingPages != 0 || st.NumPages != 5 {
		t.Fatalf("pàgines perdudes: %+v", st)
	}
	p.cache.clear()
	r, err := p.BeginRead()
	check(err)
	defer r.Close()
	if got, err := r.Read(b); err != nil || got[PageHeader] != 4 {
		t.Fatal("s'ha perdut l'última versió", err)
	}
}

// Amb només pàgines ja escrites, sense canviar l'arrel, també s'ha de confirmar.
func TestSpillOnly(t *testing.T) {
	p, _ := spillPager(t, 1)
	tx := mustBegin(t, p)
	mustAlloc(t, tx, 1)
	mustAlloc(t, tx, 2)
	if err := errors.Join(tx.Spill(), tx.Commit()); err != nil {
		t.Fatal(err)
	}
	if st := p.Stats(); st.NumPages != 4 || st.TxID != 1 {
		t.Fatalf("%+v", st)
	}
}

func TestSpillRollback(t *testing.T) {
	p, _ := spillPager(t, 1)
	tx := mustBegin(t, p)
	a, b := mustAlloc(t, tx, 1), mustAlloc(t, tx, 2)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	tx = mustBegin(t, p)
	for _, id := range []PageID{a, b} {
		if err := tx.Free(id); err != nil {
			t.Fatal(err)
		}
	}
	tx.Commit()

	r, _ := p.BeginRead()
	defer r.Close()
	before := p.Stats()
	for range 5 {
		tx = mustBegin(t, p)
		for range 20 {
			mustAlloc(t, tx, 9)
			if err := tx.Spill(); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
	}
	if after := p.Stats(); after.NumPages != before.NumPages || after.FreePages+after.PendingPages != before.FreePages+before.PendingPages {
		t.Fatalf("el Rollback no ho ha desfet tot: %+v, abans %+v", after, before)
	}
	if fi, err := os.Stat(p.f.Name()); err != nil || fi.Size() != int64(before.NumPages)*512 {
		t.Fatal("el Rollback no ha retallat el fitxer", fi.Size(), err)
	}
	// Com si un altre procés hagués mort a mitja transacció.
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(p.f.Truncate(100 * 512))
	p.fileSize = 100 * 512
	must(mustBegin(t, p).Rollback())
	if fi, err := os.Stat(p.f.Name()); err != nil || fi.Size() != int64(before.NumPages)*512 {
		t.Fatal("BeginWrite no ha retallat el fitxer", fi.Size(), err)
	}
	// Una pàgina que ha quedat a la cache es torna a fer servir amb un altre contingut.
	tx = mustBegin(t, p)
	id := mustAlloc(t, tx, 7)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	r2, _ := p.BeginRead()
	defer r2.Close()
	if got, err := r2.Read(id); err != nil || got[PageHeader] != 7 {
		t.Fatal("s'ha llegit contingut d'una transacció descartada", err)
	}
}

func TestSpillError(t *testing.T) {
	p, d := spillPager(t, 1)
	tx := mustBegin(t, p)
	mustAlloc(t, tx, 1)
	mustAlloc(t, tx, 2)
	p.durable = 0 // que no falli la meta: deixaria el Pager inservible
	d.fail = true
	if err := tx.Spill(); !errors.Is(err, errIO) {
		t.Fatal(err)
	}
	d.fail = false
	if err := tx.Spill(); !errors.Is(err, errIO) {
		t.Fatal("l'error s'ha oblidat", err)
	}
	if err := tx.Commit(); !errors.Is(err, errIO) {
		t.Fatal("s'ha confirmat una transacció fallida", err)
	}
	tx = mustBegin(t, p) // però es pot continuar
	mustAlloc(t, tx, 1)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
