package pager

import (
	"bytes"
	"encoding/binary"
	"errors"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func tmpPath(t *testing.T) string { return filepath.Join(t.TempDir(), "test.db") }

func mustCreate(t *testing.T, path string, o *Options) *Pager {
	t.Helper()
	p, err := Create(path, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func mustOpen(t *testing.T, path string, o *Options) *Pager {
	t.Helper()
	p, err := Open(path, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func fill(b []byte, v byte) {
	for i := range b {
		b[i] = v
	}
}

func filled(n int, v byte) []byte { return bytes.Repeat([]byte{v}, n) }

// sameBody compara dues pàgines sense els bytes reservats al pager.
func sameBody(a, b []byte) bool { return bytes.Equal(a[PageHeader:], b[PageHeader:]) }

func mustBegin(t *testing.T, p *Pager) *WriteTx {
	t.Helper()
	tx, err := p.BeginWrite()
	if err != nil {
		t.Fatal(err)
	}
	// Si el test falla amb la tx oberta, Close() esperaria per sempre.
	t.Cleanup(func() {
		if !tx.done {
			tx.Rollback()
		}
	})
	return tx
}

func mustAlloc(t *testing.T, tx *WriteTx, v byte) PageID {
	t.Helper()
	id, buf, err := tx.Alloc()
	if err != nil {
		t.Fatal(err)
	}
	fill(buf, v)
	return id
}

// commitOne crea una pàgina nova com a arrel i allibera l'antiga (patró COW).
func commitOne(t *testing.T, p *Pager, v byte) PageID {
	t.Helper()
	tx := mustBegin(t, p)
	old := tx.Root()
	id := mustAlloc(t, tx, v)
	if err := tx.SetRoot(id); err != nil {
		t.Fatal(err)
	}
	if old != 0 {
		if err := tx.Free(old); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return id
}

func flipByte(t *testing.T, path string, off int64) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b := make([]byte, 1)
	if _, err := f.ReadAt(b, off); err != nil {
		t.Fatal(err)
	}
	b[0] = ^b[0]
	if _, err := f.WriteAt(b, off); err != nil {
		t.Fatal(err)
	}
}

func readSlot(t *testing.T, path string, slot, ps int) []byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b := make([]byte, ps)
	if _, err := f.ReadAt(b, int64(slot*ps)); err != nil {
		t.Fatal(err)
	}
	return b
}

func writeSlot(t *testing.T, path string, slot int, b []byte) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt(b, int64(slot*len(b))); err != nil {
		t.Fatal(err)
	}
}

func readRoot(t *testing.T, p *Pager) (uint64, PageID, []byte) {
	t.Helper()
	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var b []byte
	if r.Root() != 0 {
		if b, err = r.Read(r.Root()); err != nil {
			t.Fatal(err)
		}
	}
	return r.TxID(), r.Root(), b
}

func TestCreateOpenRoundTrip(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: 1024})
	id := commitOne(t, p, 0xAB)
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p2 := mustOpen(t, path, nil) // la mida surt del fitxer
	if p2.PageSize() != 1024 {
		t.Fatalf("pageSize = %d", p2.PageSize())
	}
	txid, root, b := readRoot(t, p2)
	if txid != 1 || root != id || !sameBody(b, filled(1024, 0xAB)) {
		t.Fatalf("txid=%d root=%d len=%d", txid, root, len(b))
	}
}

func TestCreateExisting(t *testing.T) {
	path := tmpPath(t)
	mustCreate(t, path, nil)
	if _, err := Create(path, nil); !errors.Is(err, os.ErrExist) {
		t.Fatalf("esperava ErrExist, rebut %v", err)
	}
}

func TestRollback(t *testing.T) {
	p := mustCreate(t, tmpPath(t), &Options{PageSize: 512})
	tx := mustBegin(t, p)
	a := mustAlloc(t, tx, 1)
	mustAlloc(t, tx, 1)
	mustAlloc(t, tx, 1)
	tx.SetRoot(a)
	tx.Rollback()
	if st := p.Stats(); st.NumPages != 2 || st.TxID != 0 {
		t.Fatalf("%+v", st)
	}
	tx = mustBegin(t, p)
	if id := mustAlloc(t, tx, 2); id != 2 {
		t.Fatalf("després del rollback s'esperava la pàgina 2, rebut %d", id)
	}
	tx.Rollback()
}

func TestFreeReuseAndRollbackRestoresFree(t *testing.T) {
	p := mustCreate(t, tmpPath(t), &Options{PageSize: 512})
	tx := mustBegin(t, p)
	ids := []PageID{mustAlloc(t, tx, 1), mustAlloc(t, tx, 1), mustAlloc(t, tx, 1)}
	tx.Commit()
	tx = mustBegin(t, p)
	for _, id := range ids {
		if err := tx.Free(id); err != nil {
			t.Fatal(err)
		}
	}
	tx.Commit()

	tx = mustBegin(t, p) // alliberades pel tx 2, sense lectors: reutilitzables
	if got := mustAlloc(t, tx, 9); !slices.Contains(ids, got) {
		t.Fatalf("s'esperava reutilitzar una de %v, rebut %d", ids, got)
	}
	tx.Rollback()
	if st := p.Stats(); st.FreePages != 3 {
		t.Fatalf("el rollback ha de restaurar les lliures: %+v", st)
	}
}

func TestReaderPinsPages(t *testing.T) {
	p := mustCreate(t, tmpPath(t), &Options{PageSize: 512})
	a := commitOne(t, p, 1)
	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	commitOne(t, p, 2) // allibera a

	tx := mustBegin(t, p)
	var got []PageID
	for i := 0; i < 6; i++ {
		got = append(got, mustAlloc(t, tx, 7))
	}
	if slices.Contains(got, a) {
		t.Fatalf("la pàgina %d encara la veu un lector i no es pot reutilitzar", a)
	}
	tx.Rollback()

	if b, err := r.Read(a); err != nil || !sameBody(b, filled(512, 1)) {
		t.Fatalf("el lector ha de seguir veient l'estat antic: %v", err)
	}
	r.Close()

	tx = mustBegin(t, p)
	got = got[:0]
	for i := 0; i < 6; i++ {
		got = append(got, mustAlloc(t, tx, 7))
	}
	if !slices.Contains(got, a) {
		t.Fatalf("sense lectors, %d s'hauria de reutilitzar (rebut %v)", a, got)
	}
	tx.Rollback()
}

func TestMetaFallback(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: 1024})
	a := commitOne(t, p, 1)
	commitOne(t, p, 2)
	p.Close()

	flipByte(t, path, 20) // meta-pàgina 0 = tx 2 (la més nova)
	p = mustOpen(t, path, nil)
	txid, root, b := readRoot(t, p)
	if txid != 1 || root != a || !sameBody(b, filled(1024, 1)) {
		t.Fatalf("fallback incorrecte: txid=%d root=%d", txid, root)
	}
	// i es pot seguir escrivint
	c := commitOne(t, p, 3)
	if _, root, b := readRoot(t, p); root != c || b[PageHeader] != 3 {
		t.Fatal("no es pot escriure després del fallback")
	}
}

func TestBothMetasCorrupt(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: 1024})
	commitOne(t, p, 1)
	p.Close()
	flipByte(t, path, 20)
	flipByte(t, path, 1024+20)
	if _, err := Open(path, nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("esperava ErrCorrupt, rebut %v", err)
	}
}

func TestTruncatedFile(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: 512})
	commitOne(t, p, 1)
	commitOne(t, p, 2)
	p.Close()
	if err := os.Truncate(path, 512*2); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("esperava ErrCorrupt, rebut %v", err)
	}
}

func TestFreelistMultiPageSurvivesReopen(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: 512}) // 62 ids per pàgina de lliures
	tx := mustBegin(t, p)
	var ids []PageID
	for i := 0; i < 300; i++ {
		ids = append(ids, mustAlloc(t, tx, 1))
	}
	tx.Commit()
	tx = mustBegin(t, p)
	for _, id := range ids {
		tx.Free(id)
	}
	tx.Commit()
	st := p.Stats()
	if st.FreelistPages < 5 || st.PendingPages != 300 {
		t.Fatalf("%+v", st)
	}
	p.Close()

	p = mustOpen(t, path, nil)
	tx = mustBegin(t, p)
	var got []PageID
	for i := 0; i < 300; i++ {
		got = append(got, mustAlloc(t, tx, 2))
	}
	slices.Sort(got)
	if !slices.Equal(got, ids) {
		t.Fatal("les 300 pàgines lliures s'havien de reutilitzar totes")
	}
	tx.Commit()
	if after := p.Stats(); after.NumPages > st.NumPages+1 {
		t.Fatalf("el fitxer no hauria de créixer: abans %d, després %d", st.NumPages, after.NumPages)
	}
}

func TestFreelistPageCorruption(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: 512})
	a := commitOne(t, p, 1)
	_ = a
	commitOne(t, p, 2) // deixa pàgines a la llista
	r, _ := p.BeginRead()
	fl := r.Meta().Freelist
	r.Close()
	if fl == 0 {
		t.Fatal("s'esperava una llista de lliures")
	}
	p.Close()
	flipByte(t, path, int64(fl)*512+30)
	if _, err := Open(path, nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("esperava ErrCorrupt, rebut %v", err)
	}
}

func TestPageChecksum(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: 512})
	tx := mustBegin(t, p)
	a, b := mustAlloc(t, tx, 1), mustAlloc(t, tx, 2)
	tx.SetRoot(a)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	p.Close()
	pa, pb := readSlot(t, path, int(a), 512), readSlot(t, path, int(b), 512)

	read := func(id PageID) error {
		p := mustOpen(t, path, nil)
		defer p.Close()
		r, err := p.BeginRead()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		_, err = r.Read(id)
		if _, again := r.Read(id); (err == nil) != (again == nil) {
			t.Fatal("una pàgina corrupta no ha d'entrar a la cache")
		}
		return err
	}
	for off := range int64(512) {
		flipByte(t, path, int64(a)*512+off)
		if err := read(a); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("byte %d: esperava ErrCorrupt, rebut %v", off, err)
		}
		writeSlot(t, path, int(a), pa)
	}
	if err := read(a); err != nil {
		t.Fatal(err)
	}
	// Una pàgina sencera però escrita al lloc d'una altra.
	writeSlot(t, path, int(a), pb)
	if err := read(a); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("pàgina mal situada: %v", err)
	}
	if err := read(b); err != nil {
		t.Fatal(err)
	}
}

func TestErrors(t *testing.T) {
	p := mustCreate(t, tmpPath(t), &Options{PageSize: 512})
	r, _ := p.BeginRead()
	for _, id := range []PageID{0, 1, 2, 999} {
		if _, err := r.Read(id); !errors.Is(err, ErrInvalidPage) {
			t.Fatalf("Read(%d): %v", id, err)
		}
	}
	r.Close()
	if _, err := r.Read(2); !errors.Is(err, ErrTxDone) {
		t.Fatalf("Read després de Close: %v", err)
	}

	tx := mustBegin(t, p)
	id := mustAlloc(t, tx, 1)
	tx.Commit()
	tx = mustBegin(t, p)
	if err := tx.Free(0); !errors.Is(err, ErrInvalidPage) {
		t.Fatal(err)
	}
	if err := tx.Free(id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Free(id); !errors.Is(err, ErrDoubleFree) {
		t.Fatalf("esperava ErrDoubleFree, rebut %v", err)
	}
	if err := tx.SetRoot(999); !errors.Is(err, ErrInvalidPage) {
		t.Fatal(err)
	}
	tx.Rollback()
	if err := tx.Commit(); !errors.Is(err, ErrTxDone) {
		t.Fatal(err)
	}
	if _, _, err := tx.Alloc(); !errors.Is(err, ErrTxDone) {
		t.Fatal(err)
	}

	if _, err := Create(filepath.Join(t.TempDir(), "x.db"), &Options{PageSize: 1000}); err == nil {
		t.Fatal("una mida de pàgina que no és potència de 2 hauria de fallar")
	}
	p.Close()
	if _, err := p.BeginRead(); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := p.BeginWrite(); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestSecondOpenIsLocked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sense flock a Windows")
	}
	path := tmpPath(t)
	p := mustCreate(t, path, nil)
	if _, err := Open(path, nil); !errors.Is(err, ErrLocked) {
		t.Fatalf("esperava ErrLocked, rebut %v", err)
	}
	p.Close()
	mustOpen(t, path, nil)
}

func TestNoChangeCommitKeepsTxID(t *testing.T) {
	p := mustCreate(t, tmpPath(t), &Options{PageSize: 512})
	tx := mustBegin(t, p)
	tx.Commit()
	if st := p.Stats(); st.TxID != 0 {
		t.Fatalf("una tx buida no ha de fer commit: %+v", st)
	}
}

// Model: totes les pàgines han d'estar en exactament un lloc (vives segons
// el model, lliures, pendents, llista de lliures o meta-pàgines), no es pot
// donar mai dues vegades la mateixa pàgina, i el contingut ha de sobreviure
// a rollbacks i reobertures.
func TestRandomOpsAgainstModel(t *testing.T) {
	for seed := int64(1); seed <= 4; seed++ {
		runModel(t, seed)
	}
}

func runModel(t *testing.T, seed int64) {
	rng := rand.New(rand.NewSource(seed))
	path := tmpPath(t)
	opts := &Options{PageSize: 512, NoSync: true, CachePages: 16}
	p := mustCreate(t, path, opts)
	live := map[PageID]byte{}
	work := map[PageID]byte{}
	var tx *WriteTx

	account := func(where string) {
		t.Helper()
		st := p.Stats()
		got := len(live) + st.FreePages + st.PendingPages + st.FreelistPages + MetaPages
		if uint64(got) != st.NumPages {
			t.Fatalf("seed %d %s: comptabilitat incorrecta: vives=%d %+v", seed, where, len(live), st)
		}
	}
	verify := func() {
		t.Helper()
		r, err := p.BeginRead()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		for id, v := range live {
			b, err := r.Read(id)
			if err != nil || !sameBody(b, filled(512, v)) {
				t.Fatalf("seed %d: contingut incorrecte a la pàgina %d (%v)", seed, id, err)
			}
		}
	}

	for step := 0; step < 2500; step++ {
		if tx == nil {
			tx = mustBegin(t, p)
		}
		switch n := rng.Intn(100); {
		case n < 45:
			id, buf, err := tx.Alloc()
			if err != nil {
				t.Fatal(err)
			}
			if _, dup := work[id]; dup {
				t.Fatalf("seed %d: la pàgina %d s'ha donat dues vegades", seed, id)
			}
			v := byte(rng.Intn(255) + 1)
			fill(buf, v)
			work[id] = v
		case n < 75:
			if len(work) == 0 {
				continue
			}
			keys := slices.Sorted(maps.Keys(work))
			id := keys[rng.Intn(len(keys))]
			if err := tx.Free(id); err != nil {
				t.Fatal(err)
			}
			delete(work, id)
		case n < 90:
			// Caiguda simulada: totes les pàgines noves i la llista de lliures
			// han arribat al disc, però la meta-pàgina nova no. Equival a
			// restaurar la meta-pàgina que hi havia abans del commit.
			crash := rng.Intn(4) == 0
			slot := int(tx.TxID() % 2)
			var saved []byte
			if crash {
				saved = readSlot(t, path, slot, 512)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			tx = nil
			if !crash {
				live = maps.Clone(work)
				account("commit")
				continue
			}
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			writeSlot(t, path, slot, saved)
			p = mustOpen(t, path, opts)
			work = maps.Clone(live) // l'estat confirmat és l'anterior
			account("crash")
			verify()
		case n < 95:
			tx.Rollback()
			tx = nil
			work = maps.Clone(live)
			account("rollback")
		default:
			tx.Rollback()
			tx = nil
			work = maps.Clone(live)
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			p = mustOpen(t, path, opts)
			account("reopen")
			verify()
		}
	}
	if tx != nil {
		tx.Rollback()
	}
	verify()
}

func TestConcurrentSnapshots(t *testing.T) {
	p := mustCreate(t, tmpPath(t), &Options{PageSize: 512, NoSync: true, CachePages: 32})
	var stop atomic.Bool
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				r, err := p.BeginRead()
				if err != nil {
					t.Errorf("BeginRead: %v", err)
					return
				}
				if id := r.Root(); id != 0 {
					for k := 0; k < 3; k++ {
						b, err := r.Read(id)
						if err != nil {
							t.Errorf("Read: %v", err)
							r.Close()
							return
						}
						if got := binary.LittleEndian.Uint64(b[PageHeader:]); got != r.TxID() {
							t.Errorf("snapshot %d veu una pàgina escrita per la tx %d (pàgina reutilitzada massa aviat)", r.TxID(), got)
							r.Close()
							return
						}
						runtime.Gosched()
					}
				}
				r.Close()
			}
		}()
	}
	for i := 0; i < 400; i++ {
		tx := mustBegin(t, p)
		old := tx.Root()
		id, buf, _ := tx.Alloc()
		binary.LittleEndian.PutUint64(buf[PageHeader:], tx.TxID())
		junk, jb, _ := tx.Alloc()
		fill(jb, 0xEE)
		tx.Free(junk) // exercita el camí d'alliberar dins la mateixa tx
		tx.SetRoot(id)
		if old != 0 {
			tx.Free(old)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	stop.Store(true)
	wg.Wait()
}
