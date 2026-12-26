//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows

package pager

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Two Opens of the same process behave like two processes, because the locks
// belong to each Open.

func sharedOpts(ps int) *Options {
	return &Options{PageSize: ps, NoSync: true, Shared: true, BusyTimeout: 5 * time.Second}
}

func replaceRoot(t *testing.T, p *Pager, v byte) PageID {
	t.Helper()
	tx := mustBegin(t, p)
	if old := tx.Root(); old != 0 {
		if err := tx.Free(old); err != nil {
			t.Fatal(err)
		}
	}
	id := mustAlloc(t, tx, v)
	if err := errors.Join(tx.SetRoot(id), tx.Commit()); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSharedModes(t *testing.T) {
	path := tmpPath(t)
	a := mustCreate(t, path, sharedOpts(512))
	b := mustOpen(t, path, sharedOpts(0))
	if _, err := Open(path, nil); !errors.Is(err, ErrLocked) {
		t.Fatalf("exclusive with shared ones open: %v", err)
	}
	if _, err := Create(path, sharedOpts(512)); !errors.Is(err, os.ErrExist) {
		t.Fatalf("Create over an existing one: %v", err)
	}
	a.Close()
	b.Close()
	c := mustOpen(t, path, nil)
	if _, err := Open(path, sharedOpts(0)); !errors.Is(err, ErrLocked) {
		t.Fatalf("shared with an exclusive one open: %v", err)
	}
	c.Close()
	ents, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(ents) != 2 {
		t.Fatalf("there must be the file and the readers one: %v %v", ents, err)
	}
	if err := os.WriteFile(path+ReadersSuffix, []byte("something else"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, sharedOpts(0)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("strange readers file: %v", err)
	}
}

func TestSharedWritersTakeTurns(t *testing.T) {
	path := tmpPath(t)
	a := mustCreate(t, path, sharedOpts(512))
	o := sharedOpts(0)
	o.BusyTimeout = 30 * time.Millisecond
	b := mustOpen(t, path, o)
	tx := mustBegin(t, a)
	if _, err := b.BeginWrite(); !errors.Is(err, ErrBusy) {
		t.Fatalf("second writer: %v", err)
	}
	r, err := b.BeginRead() // reading waits for nobody
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	for i := range 20 { // the ErrBusy has left no lock
		replaceRoot(t, []*Pager{a, b}[i%2], byte(i))
	}
	if got := a.Stats(); pagesOf(got) != func() Stats { s := pagesOf(b.Stats()); s.CachePages = got.CachePages; return s }() {
		t.Fatalf("different states: %+v %+v", got, b.Stats())
	}
}

// Opening and closing the file again must not take away the locks of the others,
// as it would happen with POSIX locks without care.
func TestSharedCloseKeepsOthersLocks(t *testing.T) {
	path := tmpPath(t)
	a := mustCreate(t, path, sharedOpts(512))
	replaceRoot(t, a, 1)
	r, err := a.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	tx := mustBegin(t, a)
	for range 3 {
		mustOpen(t, path, sharedOpts(0)).Close()
		if _, err := Open(path, nil); !errors.Is(err, ErrLocked) {
			t.Fatal(err)
		}
	}
	o := sharedOpts(0)
	o.BusyTimeout = 30 * time.Millisecond
	b := mustOpen(t, path, o)
	if _, err := b.BeginWrite(); !errors.Is(err, ErrBusy) {
		t.Fatalf("the turn has been lost: %v", err)
	}
	tx.Rollback()
	for i := range 20 {
		replaceRoot(t, b, byte(i))
	}
	if n := b.Stats().PendingPages; n < 20 {
		t.Fatalf("the reader of a has been lost: only %d pages are retained", n)
	}
	r.Close()
}

// A process that never stops writing must not leave the others without a turn.
func TestSharedWriterIsNotStarved(t *testing.T) {
	path := tmpPath(t)
	a := mustCreate(t, path, sharedOpts(512))
	b := mustOpen(t, path, sharedOpts(0))
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			tx, err := a.BeginWrite()
			if err != nil {
				t.Error(err)
				return
			}
			time.Sleep(3 * time.Millisecond) // as if it waited for the disk
			tx.Rollback()
		}
	}()
	t0 := time.Now()
	for range 20 {
		time.Sleep(time.Millisecond) // until the other one has the turn again
		replaceRoot(t, b, 1)
	}
	d := time.Since(t0)
	close(stop)
	<-done
	t.Logf("20 commits: %v", d)
	if d > time.Second {
		t.Fatalf("20 commits took %v", d)
	}
}

// A slot of a dead process must not retain pages, and it must be reused.
func TestSharedDeadReader(t *testing.T) {
	path := tmpPath(t)
	a := mustCreate(t, path, sharedOpts(512))
	replaceRoot(t, a, 1)
	dead, err := Open(path, sharedOpts(0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dead.BeginRead(); err != nil {
		t.Fatal(err)
	}
	for i := range 50 {
		replaceRoot(t, a, byte(i))
	}
	if n := a.Stats().PendingPages; n < 50 {
		t.Fatalf("the live reader only retains %d pages", n)
	}
	// This is what dying means: the operating system closes the files and nobody
	// cleans up anything.
	dead.shared.die()
	dead.f.Close()
	replaceRoot(t, a, 2)
	if n := a.Stats().PendingPages; n > 5 {
		t.Fatalf("a dead reader retains %d pages", n)
	}
	b := mustOpen(t, path, sharedOpts(0))
	if b.shared.slot != dead.shared.slot {
		t.Fatalf("slot %d, want %d", b.shared.slot, dead.shared.slot)
	}
	noRetention := func(what string) {
		t.Helper()
		for i := range 20 {
			replaceRoot(t, a, byte(i))
		}
		if n := a.Stats().PendingPages; n > 5 {
			t.Fatalf("%s: %d pages are retained", what, n)
		}
	}
	noRetention("inherited slot") // it must not inherit its reader
	r, err := b.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	noRetention("closed reader")
}

// If BeginWrite fails, it must let go of the turn of all the processes.
func TestSharedFailedBeginWrite(t *testing.T) {
	path := tmpPath(t)
	a := mustCreate(t, path, sharedOpts(512))
	b := mustOpen(t, path, sharedOpts(0))
	replaceRoot(t, a, 1)
	replaceRoot(t, b, 2)
	replaceRoot(t, b, 3)
	flipByte(t, path, int64(b.meta.Freelist)*512+100)
	if _, err := a.BeginWrite(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("damaged free list: %v", err)
	}
	replaceRoot(t, b, 4) // it has it in memory: it must not read it again
	replaceRoot(t, a, 5)
}

func TestFreelistRunFromTheFuture(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, sharedOpts(512))
	replaceRoot(t, p, 1)
	replaceRoot(t, p, 2)
	id := p.meta.Freelist
	p.Close()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	page := b[id*512:][:512]
	clear(page)
	marshalFreelist(page, p.packFreelist([]freeRun{{99, spans{{2, 1}}}})[0], 0)
	sealPage(id, page, 2)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, nil); !errors.Is(err, ErrCorrupt) {
		t.Fatal(err)
	}
}

// If a writer dies halfway through a commit, the others go on from the previous
// meta.
func TestSharedWriterDiesMidCommit(t *testing.T) {
	path := tmpPath(t)
	a := mustCreate(t, path, sharedOpts(512))
	for i := range 10 {
		replaceRoot(t, a, byte(i))
	}
	dead, err := Open(path, sharedOpts(0))
	if err != nil {
		t.Fatal(err)
	}
	tx, err := dead.BeginWrite()
	if err != nil {
		t.Fatal(err)
	}
	for range 30 { // free and new pages, left half written
		id, buf, err := tx.Alloc()
		if err != nil {
			t.Fatal(err)
		}
		fill(buf, 0xEE)
		if _, err := dead.f.WriteAt(buf, int64(id)*512); err != nil {
			t.Fatal(err)
		}
	}
	dead.shared.die()
	dead.f.Close()
	for i := range 10 {
		replaceRoot(t, a, byte(100+i))
		if _, _, b := readRoot(t, a); !sameBody(b, filled(512-PageTrailer, byte(100+i))) {
			t.Fatal("wrong content")
		}
	}
	a.Close()
	mustOpen(t, path, nil)
}

// Several Pagers commit and hold snapshots at the same time: each reader must
// always see what was there when it started, and no page must be lost.
func TestSharedRandomModel(t *testing.T) {
	for seed := range int64(30) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { runSharedModel(t, seed) })
	}
}

func runSharedModel(t *testing.T, seed int64) {
	rng := rand.New(rand.NewSource(seed))
	path := tmpPath(t)
	type snap struct {
		r     *ReadTx
		pages map[PageID]byte
	}
	opts := sharedOpts(512)
	opts.CachePages = []int{0, 4, -1}[seed%3]
	ps := []*Pager{mustCreate(t, path, opts), mustOpen(t, path, opts), mustOpen(t, path, opts)}
	snaps := make([][]snap, len(ps))
	live := map[PageID]byte{} // live pages of the last version

	verify := func(s snap) {
		t.Helper()
		for id, v := range s.pages {
			b, err := s.r.Read(id)
			if err != nil || !bytes.Equal(b[PageHeader:], filled(512-PageHeader-PageTrailer, v)) {
				t.Fatalf("snapshot %d: page %d is not its own (%v)", s.r.TxID(), id, err)
			}
		}
	}
	for step := range 400 {
		i := rng.Intn(len(ps))
		p := ps[i]
		switch n := rng.Intn(100); {
		case n < 50:
			tx := mustBegin(t, p)
			next := map[PageID]byte{}
			for id, v := range live {
				if b, err := tx.Read(id); err != nil || b[100] != v {
					t.Fatalf("step %d: the writer does not see page %d (%v)", step, id, err)
				}
				if rng.Intn(3) == 0 {
					if err := tx.Free(id); err != nil {
						t.Fatal(err)
					}
				} else {
					next[id] = v
				}
			}
			for range rng.Intn(8) {
				v := byte(rng.Intn(256))
				next[mustAlloc(t, tx, v)] = v
			}
			if rng.Intn(5) == 0 {
				tx.Rollback()
				continue
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			live = next
		case n < 70:
			r, err := p.BeginRead()
			if err != nil {
				t.Fatal(err)
			}
			s := snap{r, live}
			snaps[i] = append(snaps[i], s)
			verify(s)
		case n < 85 && len(snaps[i]) > 0:
			j := rng.Intn(len(snaps[i]))
			verify(snaps[i][j])
			if err := snaps[i][j].r.Close(); err != nil {
				t.Fatal(err)
			}
			snaps[i] = append(snaps[i][:j:j], snaps[i][j+1:]...)
		case n < 90:
			for _, s := range snaps[i] {
				s.r.Close()
			}
			snaps[i] = nil
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			ps[i] = mustOpen(t, path, opts)
		default:
			for _, ss := range snaps {
				for _, s := range ss {
					verify(s)
				}
			}
			s := p.Stats()
			if n := MetaPages + len(live) + s.FreePages + s.PendingPages + s.FreelistPages; uint64(n) != s.NumPages {
				t.Fatalf("step %d: lost pages: %d of %+v", step, n, s)
			}
		}
	}
	for i, p := range ps {
		for _, s := range snaps[i] {
			verify(s)
			s.r.Close()
		}
		p.Close()
	}
	mustOpen(t, path, nil)
}

func TestSharedWriterContext(t *testing.T) {
	path := tmpPath(t)
	a := mustCreate(t, path, sharedOpts(512))
	b := mustOpen(t, path, sharedOpts(0))
	tx := mustBegin(t, a)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := b.BeginWriteContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatal("it waited", d)
	}
	tx.Rollback()
	replaceRoot(t, b, 1) // it has left no lock
}

// Through a symbolic link it is the same readers file. Under another name that
// is not a link (the file renamed while open), or after deleting the readers
// file, it cannot be opened: the others would not see its readers.
func TestSharedOtherNames(t *testing.T) {
	path := tmpPath(t)
	dir := filepath.Dir(path)
	a := mustCreate(t, path, sharedOpts(512))
	defer a.Close()
	replaceRoot(t, a, 1)

	link := filepath.Join(dir, "link.db")
	if err := os.Symlink(path, link); err != nil {
		t.Log("without symbolic links:", err)
	} else {
		o := sharedOpts(0)
		o.ReadOnly = true // the data file can only be read
		b := mustOpen(t, link, o)
		if _, err := os.Lstat(link + ReadersSuffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("another readers file:", err)
		}
		r, err := b.BeginRead()
		if err != nil {
			t.Fatal(err)
		}
		for i := range 50 {
			replaceRoot(t, a, byte(i))
		}
		if n := a.Stats().PendingPages; n < 50 {
			t.Fatalf("the reader through the link only retains %d pages", n)
		}
		if err := errors.Join(r.Close(), b.Close()); err != nil {
			t.Fatal(err)
		}
	}

	moved := filepath.Join(dir, "moved.db")
	if err := os.Rename(path, moved); err != nil {
		t.Log("an open file cannot be renamed:", err) // Windows
	} else {
		if _, err := Open(moved, sharedOpts(0)); !errors.Is(err, ErrLocked) {
			t.Fatalf("renamed while open: %v", err)
		}
		if err := os.Rename(moved, path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(path + ReadersSuffix); err != nil {
		t.Log("an open readers file cannot be deleted:", err) // Windows
	} else if _, err := Open(path, sharedOpts(0)); !errors.Is(err, ErrLocked) {
		t.Fatalf("readers file deleted while open: %v", err)
	}

	// The one that was open goes on, and once it is closed the file opens again.
	replaceRoot(t, a, 2)
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	mustOpen(t, path, sharedOpts(0)).Close()
}

// A process that died leaves nothing behind in this one: once its files are
// closed, the file can be opened even with a new readers file.
func TestSharedAfterDeath(t *testing.T) {
	path := tmpPath(t)
	dead := mustCreate(t, path, sharedOpts(512))
	dead.shared.die()
	dead.f.Close()
	if err := os.Remove(path + ReadersSuffix); err != nil {
		t.Fatal(err)
	}
	mustOpen(t, path, sharedOpts(0)).Close()
}
