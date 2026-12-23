package pager

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// slowDisk is a disk whose Sync takes a while, as the real ones, and can fail.
type slowDisk struct {
	disk
	wait  time.Duration
	syncs atomic.Int64
	fail  atomic.Bool
}

func (d *slowDisk) Sync() error {
	d.syncs.Add(1)
	time.Sleep(d.wait)
	if d.fail.Load() {
		return errIO
	}
	return nil
}

func groupPager(t *testing.T, wait time.Duration) (*Pager, *slowDisk) {
	t.Helper()
	path := tmpPath(t)
	mustCreate(t, path, &Options{PageSize: 512}).Close()
	var d *slowDisk
	p := mustOpen(t, path, &Options{CachePages: 4, wrap: func(x disk) disk { d = &slowDisk{disk: x, wait: wait}; return d }})
	return p, d
}

// Several goroutines commit at once: they share the fsyncs, each one sees its
// own as soon as it is committed, and nobody sees one that is not on disk.
func TestGroupCommit(t *testing.T) {
	p, d := groupPager(t, 2*time.Millisecond)
	const writers, each = 8, 40
	var wg sync.WaitGroup
	var last atomic.Uint64 // the last one that has returned
	stop := make(chan struct{})
	for range writers {
		wg.Go(func() {
			for i := range each {
				tx, err := p.BeginWrite()
				if err != nil {
					t.Error(err)
					return
				}
				if old := tx.Root(); old != 0 {
					if err := tx.Free(old); err != nil {
						t.Error(err)
					}
				}
				id, buf, err := tx.Alloc()
				if err != nil {
					t.Error(err)
				}
				for j := PageHeader; j < len(buf); j++ {
					buf[j] = byte(id)
				}
				tx.SetRoot(id)
				if i%10 == 9 {
					err = tx.Rollback()
				} else {
					err = tx.Commit()
				}
				if err != nil {
					t.Error(err)
					return
				}
				last.Store(max(last.Load(), p.durableTxID()))
			}
		})
	}
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				after := last.Load()
				r, err := p.BeginRead()
				if err != nil {
					t.Error(err)
					return
				}
				if durable := p.durableTxID(); r.TxID() < after || r.TxID() > durable {
					t.Errorf("a reader sees %d: %d had been committed, and %d is on disk", r.TxID(), after, durable)
				}
				for range 3 { // meanwhile its page must not be reused
					if id := r.Root(); id != 0 {
						if b, err := r.Read(id); err != nil || b[PageHeader+4] != byte(id) || b[len(b)-1] != byte(id) {
							t.Errorf("the page %d of a reader has changed: %v", id, err)
						}
					}
					time.Sleep(100 * time.Microsecond)
				}
				r.Close()
			}
		})
	}
	wg.Wait()
	close(stop)
	readers.Wait()
	commits := int64(writers * each * 9 / 10)
	if n := d.syncs.Load(); n > commits {
		t.Errorf("%d fsyncs for %d commits: on their own they would be %d", n, commits, 2*commits)
	}
	st := p.Stats()
	if n := MetaPages + 1 + st.FreePages + st.PendingPages + st.FreelistPages; uint64(n) != st.NumPages || st.NumPages > 200 {
		t.Errorf("lost pages, or too many: %+v", st)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

// begun makes a commit and stays before waiting for the disk.
func begun(t *testing.T, p *Pager, free ...PageID) (txid uint64, page PageID) {
	t.Helper()
	tx := mustBegin(t, p)
	for _, id := range free {
		if err := tx.Free(id); err != nil {
			t.Fatal(err)
		}
	}
	page = mustAlloc(t, tx, 1)
	tx.SetRoot(page)
	txid, err := tx.enter()
	if err != nil {
		t.Fatal(err)
	}
	return txid, page
}

// A writer that has seen a commit that is not on disk yet does not end before
// it is, also if it saves nothing.
func TestGroupWaitsForWhatItSaw(t *testing.T) {
	for name, end := range map[string]func(*WriteTx) error{"commit": (*WriteTx).Commit, "rollback": (*WriteTx).Rollback} {
		p, _ := groupPager(t, 0)
		commitOne(t, p, 1)
		txid, page := begun(t, p)
		if r, err := p.BeginRead(); err != nil || r.TxID() >= txid || r.Root() == page {
			t.Fatal(name, "a reader sees what is not on disk", err)
		}
		if p.durableTxID() >= txid {
			t.Fatal(name, "it is already on disk")
		}
		tx := mustBegin(t, p)
		if tx.Root() != page {
			t.Fatal(name, "a writer must go on from the last commit")
		}
		if err := end(tx); err != nil {
			t.Fatal(name, err)
		}
		if p.durableTxID() < txid {
			t.Error(name, "it has ended before what it saw is on disk")
		}
	}
}

// If the disk fails, those that wait get the error, and those that were already
// on disk do not.
func TestGroupFails(t *testing.T) {
	p, d := groupPager(t, 0)
	commitOne(t, p, 1)
	first, _ := begun(t, p)
	if err := p.settle(first); err != nil {
		t.Fatal(err)
	}
	second, _ := begun(t, p)
	third, _ := begun(t, p)
	d.fail.Store(true)
	if err := p.settle(third); !errors.Is(err, errIO) {
		t.Fatal(err)
	}
	d.fail.Store(false)
	if err := p.settle(second); !errors.Is(err, ErrFailed) {
		t.Fatal(err)
	}
	if err := p.settle(first); err != nil {
		t.Fatal("it was on disk before the error:", err)
	}
	if _, err := p.BeginWrite(); !errors.Is(err, ErrFailed) {
		t.Fatal(err)
	}
	r, err := p.BeginRead()
	if err != nil || r.TxID() != first {
		t.Fatal("the readers must stay where they were:", err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err) // each Commit has told its own
	}
}

// A reader that begins when a writer has already looked for the oldest one, and
// a flush that ends right then.
func TestGroupReaderDuringBegin(t *testing.T) {
	p, _ := groupPager(t, 0)
	_, page := begun(t, p)
	if err := p.settle(p.meta.TxID); err != nil {
		t.Fatal(err)
	}
	txid, _ := begun(t, p, page)

	oldest, err := p.enterWriter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.BeginRead()
	if err != nil || r.Root() != page {
		t.Fatal(err)
	}
	if err := p.settle(txid); err != nil {
		t.Fatal(err)
	}
	p.relaxed.release(p)
	found := false
	for freed, s := range p.pending {
		if slices.ContainsFunc(s, func(s span) bool { return s.start <= page && page < s.end() }) {
			if found = true; freed <= oldest {
				t.Errorf("the page of the reader would be reused: freed by %d, oldest reader %d", freed, oldest)
			}
		}
	}
	if !found {
		t.Error("the test proves nothing: the page is not pending")
	}
}
