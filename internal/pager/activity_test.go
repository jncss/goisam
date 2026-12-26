package pager

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestActivity(t *testing.T) {
	const wait = 10 * time.Millisecond
	p, d := groupPager(t, wait)
	defer p.Close()
	p.busy = wait
	if s := p.Stats(); s.Reads+s.Writes+s.Busy+s.Syncs != 0 || s.TurnWait+s.SyncTime+s.OldestRead != 0 || s.OpenReads != 0 {
		t.Fatalf("%+v", s)
	}

	// Writes, those that do not get the turn, and the disk.
	w, err := p.BeginWrite()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.BeginWrite(); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	p.busy = time.Minute // far from the limit of ctx: the clock of Windows goes in steps of 15 ms
	ctx, cancel := context.WithTimeout(context.Background(), wait/2)
	defer cancel()
	if _, err := p.BeginWriteContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	id, buf, err := w.Alloc()
	if err != nil {
		t.Fatal(err)
	}
	buf[8] = 1
	if err := w.SetRoot(id); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit(); err != nil {
		t.Fatal(err)
	}
	s := p.Stats()
	if s.Writes != 1 || s.Busy != 1 || s.TurnWait < wait || s.Syncs != uint64(d.syncs.Load()) || s.Syncs < 2 || s.SyncTime < wait {
		t.Fatalf("%+v, %d syncs", s, d.syncs.Load())
	}

	// The oldest reader, in whatever order they are closed.
	for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		var r [3]*ReadTx
		for i := range r {
			if r[i], err = p.BeginRead(); err != nil {
				t.Fatal(err)
			}
		}
		open := []*ReadTx{r[0], r[1], r[2]}
		for n, i := range order {
			if p.oldest != open[0] || p.newest != open[len(open)-1] || p.Stats().OpenReads != 3-n {
				t.Fatal(order, n)
			}
			r[i].Close()
			r[i].Close() // the second one does nothing
			for j, x := range open {
				if x == r[i] {
					open = append(open[:j], open[j+1:]...)
					break
				}
			}
		}
		if s := p.Stats(); p.oldest != nil || p.newest != nil || s.OpenReads != 0 || s.OldestRead != 0 {
			t.Fatalf("%v: %+v", order, s)
		}
	}
	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(wait)
	if s := p.Stats(); s.Reads != 19 || s.OpenReads != 1 || s.OldestRead < wait/2 || s.OldestRead > time.Minute {
		t.Fatalf("%+v", s)
	}
	r.Close()
}

// With SyncEvery nobody is waiting when the disk fails: OnFail tells it.
func TestOnFail(t *testing.T) {
	path := tmpPath(t)
	mustCreate(t, path, &Options{PageSize: 512}).Close()
	var calls atomic.Int64
	told := make(chan error, 10)
	d := &slowDisk{}
	p := mustOpen(t, path, &Options{SyncEvery: time.Millisecond,
		OnFail: func(err error) { calls.Add(1); told <- err },
		wrap:   func(x disk) disk { d.disk = x; return d }})
	write := func() error {
		w, err := p.BeginWrite()
		if err != nil {
			return err
		}
		id, _, err := w.Alloc()
		if err != nil {
			return err
		}
		if err := w.SetRoot(id); err != nil {
			return err
		}
		return w.Commit()
	}
	if err := errors.Join(write(), p.Sync()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("nothing has failed yet")
	}
	d.fail.Store(true)
	if err := write(); err != nil {
		t.Fatal(err) // it does not wait for the disk
	}
	select {
	case err := <-told:
		if !errors.Is(err, errIO) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("nobody has been told")
	}
	if err := write(); !errors.Is(err, ErrFailed) {
		t.Fatal(err)
	}
	p.Close()
	if n := calls.Load(); n != 1 {
		t.Fatal(n)
	}
}

// pagesOf leaves only what Stats says of the file, and not what has been done.
func pagesOf(s Stats) Stats {
	return Stats{Format: s.Format, PageSize: s.PageSize, TxID: s.TxID, NumPages: s.NumPages, FreePages: s.FreePages,
		PendingPages: s.PendingPages, FreelistPages: s.FreelistPages, CachePages: s.CachePages}
}
