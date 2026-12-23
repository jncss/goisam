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

// sameBody compares two pages without the bytes reserved for the pager.
func sameBody(a, b []byte) bool { return bytes.Equal(a[PageHeader:], b[PageHeader:]) }

func mustBegin(t *testing.T, p *Pager) *WriteTx {
	t.Helper()
	tx, err := p.BeginWrite()
	if err != nil {
		t.Fatal(err)
	}
	// If the test fails with the tx open, Close() would wait forever.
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

// commitOne creates a new page as the root and frees the old one (COW pattern).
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
	p2 := mustOpen(t, path, nil) // the size comes from the file
	if p2.PageSize() != 1024 {
		t.Fatalf("pageSize = %d", p2.PageSize())
	}
	txid, root, b := readRoot(t, p2)
	if txid != 1 || root != id || !sameBody(b, filled(1024-PageTrailer, 0xAB)) {
		t.Fatalf("txid=%d root=%d len=%d", txid, root, len(b))
	}
}

func TestCreateExisting(t *testing.T) {
	path := tmpPath(t)
	mustCreate(t, path, nil)
	if _, err := Create(path, nil); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected ErrExist, got %v", err)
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
		t.Fatalf("after the rollback page 2 was expected, got %d", id)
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

	tx = mustBegin(t, p) // freed by tx 2, without readers: reusable
	if got := mustAlloc(t, tx, 9); !slices.Contains(ids, got) {
		t.Fatalf("one of %v should have been reused, got %d", ids, got)
	}
	tx.Rollback()
	for _, id := range ids {
		if !slices.ContainsFunc(p.free, func(s span) bool { return s.start <= id && id < s.end() }) {
			t.Fatalf("the rollback must restore the free ones: %d is not in %v", id, p.free)
		}
	}
}

func TestReaderPinsPages(t *testing.T) {
	p := mustCreate(t, tmpPath(t), &Options{PageSize: 512})
	a := commitOne(t, p, 1)
	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	commitOne(t, p, 2) // frees a

	tx := mustBegin(t, p)
	var got []PageID
	for i := 0; i < 6; i++ {
		got = append(got, mustAlloc(t, tx, 7))
	}
	if slices.Contains(got, a) {
		t.Fatalf("a reader still sees page %d and it cannot be reused", a)
	}
	tx.Rollback()

	if b, err := r.Read(a); err != nil || !sameBody(b, filled(512-PageTrailer, 1)) {
		t.Fatalf("the reader must still see the old state: %v", err)
	}
	r.Close()

	tx = mustBegin(t, p)
	got = got[:0]
	for i := 0; i < 6; i++ {
		got = append(got, mustAlloc(t, tx, 7))
	}
	if !slices.Contains(got, a) {
		t.Fatalf("without readers, %d should be reused (got %v)", a, got)
	}
	tx.Rollback()
}

func TestMetaFallback(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: 1024})
	a := commitOne(t, p, 1)
	commitOne(t, p, 2)
	p.Close()

	flipByte(t, path, 20) // meta page 0 = tx 2 (the newest)
	p = mustOpen(t, path, nil)
	txid, root, b := readRoot(t, p)
	if txid != 1 || root != a || !sameBody(b, filled(1024-PageTrailer, 1)) {
		t.Fatalf("wrong fallback: txid=%d root=%d", txid, root)
	}
	// and writing is still possible
	c := commitOne(t, p, 3)
	if _, root, b := readRoot(t, p); root != c || b[PageHeader] != 3 {
		t.Fatal("cannot write after the fallback")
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
		t.Fatalf("expected ErrCorrupt, got %v", err)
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
		t.Fatalf("expected ErrCorrupt, got %v", err)
	}
}

func TestFreelistMultiPageSurvivesReopen(t *testing.T) {
	const n = 3000
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: 512}) // 2 bytes per lone page: 228 per free list page
	tx := mustBegin(t, p)
	var ids []PageID
	for i := 0; i < n; i++ {
		ids = append(ids, mustAlloc(t, tx, 1))
	}
	tx.Commit()
	tx = mustBegin(t, p)
	var freed []PageID
	for i, id := range ids {
		if i%2 == 0 { // so that no two are consecutive
			tx.Free(id)
			freed = append(freed, id)
		}
	}
	tx.Commit()
	st := p.Stats()
	if st.FreelistPages < 5 || st.PendingPages != n/2 {
		t.Fatalf("%+v", st)
	}
	p.Close()

	p = mustOpen(t, path, nil)
	tx = mustBegin(t, p)
	var got []PageID
	for i := 0; i < n/2; i++ {
		got = append(got, mustAlloc(t, tx, 2))
	}
	// There are also those that the pager had in reserve for the list.
	for _, id := range got {
		if _, live := slices.BinarySearch(ids, id); live && !slices.Contains(freed, id) || uint64(id) >= st.NumPages {
			t.Fatalf("page %d was not free", id)
		}
	}
	tx.Commit()
	if after := p.Stats(); after.NumPages > st.NumPages+1 {
		t.Fatalf("the file should not grow: before %d, after %d", st.NumPages, after.NumPages)
	}
}

// After freeing many consecutive pages, a commit writes a free list of a page,
// and not one of 8 bytes per page.
func TestFreelistOfSpans(t *testing.T) {
	const n = 20000
	p := mustCreate(t, tmpPath(t), &Options{PageSize: 512, NoSync: true})
	tx := mustBegin(t, p)
	var ids []PageID
	for i := 0; i < n; i++ {
		ids = append(ids, mustAlloc(t, tx, 1))
	}
	tx.Commit()
	tx = mustBegin(t, p)
	for _, id := range ids {
		tx.Free(id)
	}
	tx.Commit()
	for range 3 {
		commitOne(t, p, 3)
		if st := p.Stats(); st.FreelistPages != 1 || st.FreePages+st.PendingPages < n-10 {
			t.Fatalf("%+v", st)
		}
	}
}

func TestFreelistPageCorruption(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: 512})
	a := commitOne(t, p, 1)
	_ = a
	commitOne(t, p, 2) // leaves pages in the list
	r, _ := p.BeginRead()
	fl := r.Meta().Freelist
	r.Close()
	if fl == 0 {
		t.Fatal("a free list was expected")
	}
	p.Close()
	flipByte(t, path, int64(fl)*512+30)
	if _, err := Open(path, nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("expected ErrCorrupt, got %v", err)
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
			t.Fatal("a corrupt page must not get into the cache")
		}
		return err
	}
	for off := range int64(512) {
		flipByte(t, path, int64(a)*512+off)
		if err := read(a); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("byte %d: expected ErrCorrupt, got %v", off, err)
		}
		writeSlot(t, path, int(a), pa)
	}
	if err := read(a); err != nil {
		t.Fatal(err)
	}
	// A whole page, but written in the place of another.
	writeSlot(t, path, int(a), pb)
	if err := read(a); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("misplaced page: %v", err)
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
		t.Fatalf("Read after Close: %v", err)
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
		t.Fatalf("expected ErrDoubleFree, got %v", err)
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
		t.Fatal("a page size that is not a power of 2 should fail")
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
	path := tmpPath(t)
	p := mustCreate(t, path, nil)
	if _, err := Open(path, nil); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected ErrLocked, got %v", err)
	}
	p.Close()
	mustOpen(t, path, nil)
}

func TestNoChangeCommitKeepsTxID(t *testing.T) {
	p := mustCreate(t, tmpPath(t), &Options{PageSize: 512})
	tx := mustBegin(t, p)
	tx.Commit()
	if st := p.Stats(); st.TxID != 0 {
		t.Fatalf("an empty tx must not commit: %+v", st)
	}
}

// Model: every page must be in exactly one place (live according to the model,
// free, pending, free list or meta pages), the same page can never be given
// twice, and the content must survive rollbacks and reopenings.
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
			t.Fatalf("seed %d %s: wrong accounting: live=%d %+v", seed, where, len(live), st)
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
			if err != nil || !sameBody(b, filled(512-PageTrailer, v)) {
				t.Fatalf("seed %d: wrong content in page %d (%v)", seed, id, err)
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
				t.Fatalf("seed %d: page %d was given twice", seed, id)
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
			// Simulated crash: all the new pages and the free list have reached the disk,
			// but the new meta page has not. It is the same as restoring the meta page from
			// before the commit.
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
			work = maps.Clone(live) // the committed state is the previous one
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
							t.Errorf("snapshot %d sees a page written by tx %d (page reused too early)", r.TxID(), got)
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
		tx.Free(junk) // exercises freeing within the same tx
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
