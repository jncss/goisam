package pager

import (
	"errors"
	"testing"
	"time"
)

func TestBusyTimeout(t *testing.T) {
	p := mustCreate(t, tmpPath(t), &Options{BusyTimeout: 20 * time.Millisecond})
	tx := mustBegin(t, p)
	if _, err := p.BeginWrite(); !errors.Is(err, ErrBusy) {
		t.Fatalf("BeginWrite: %v", err)
	}
	if err := p.Close(); !errors.Is(err, ErrBusy) {
		t.Fatalf("Close: %v", err)
	}
	// A failed attempt must not take or release the turn, nor close anything.
	if _, err := p.BeginWrite(); !errors.Is(err, ErrBusy) {
		t.Fatalf("second BeginWrite: %v", err)
	}
	id := mustAlloc(t, tx, 7)
	if err := tx.SetRoot(id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, root, _ := readRoot(t, p); root != id {
		t.Fatalf("root %d, want %d", root, id)
	}
	tx = mustBegin(t, p)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

// Whoever waits must get in when the other finishes, with a limit and without.
func TestWriterWaitsForTurn(t *testing.T) {
	for _, d := range []time.Duration{0, time.Minute} {
		p := mustCreate(t, tmpPath(t), &Options{BusyTimeout: d})
		tx := mustBegin(t, p)
		got := make(chan error, 1)
		go func() {
			tx2, err := p.BeginWrite()
			if err == nil {
				err = tx2.Rollback()
			}
			got <- err
		}()
		select {
		case err := <-got:
			t.Fatalf("limit %v: it did not wait (%v)", d, err)
		case <-time.After(30 * time.Millisecond):
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-got:
			if err != nil {
				t.Fatalf("limit %v: %v", d, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("limit %v: it never got in", d)
		}
	}
}

// Stats must always match the committed state, also with an open writer, after
// a rollback and after reopening.
func TestStatsDuringWrite(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{BusyTimeout: 20 * time.Millisecond})
	a := commitOne(t, p, 1)
	tx := mustBegin(t, p)
	if err := tx.SetRoot(mustAlloc(t, tx, 2)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Free(a); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	check := func(what string, p *Pager) Stats {
		t.Helper()
		s := p.Stats()
		// The only live data page is the root.
		if n := MetaPages + 1 + s.FreePages + s.PendingPages + s.FreelistPages; uint64(n) != s.NumPages {
			t.Fatalf("%s: it does not add up: %+v", what, s)
		}
		return s
	}
	before := check("after the commit", p)
	if before.PendingPages == 0 {
		t.Fatalf("nothing is pending: %+v", before)
	}
	tx = mustBegin(t, p)
	mustAlloc(t, tx, 3)
	mustAlloc(t, tx, 4)
	if s := check("with a writer", p); pagesOf(s) != pagesOf(before) {
		t.Fatalf("it changed without a commit: %+v, before %+v", s, before)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	check("after the rollback", p)
	if n := p.count().pending; n > len(p.relaxed.reserve) {
		t.Fatalf("the pending ones should be free by now: %d", n)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	check("reopened", mustOpen(t, path, nil))
}

// The counters and the meta must be published at once: Stats must never see a
// mix of two commits.
func TestStatsIsConsistentWhileCommitting(t *testing.T) {
	p := mustCreate(t, tmpPath(t), &Options{NoSync: true})
	root := commitOne(t, p, 1)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			s := p.Stats()
			if n := MetaPages + 1 + s.FreePages + s.PendingPages + s.FreelistPages; uint64(n) != s.NumPages {
				t.Errorf("it does not add up: %+v", s)
				return
			}
		}
	}()
	defer func() { close(stop); <-done }()
	// With an open reader nothing is reused: the file grows with each commit.
	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for i := range 400 {
		tx := mustBegin(t, p)
		if err := tx.Free(root); err != nil {
			t.Fatal(err)
		}
		root = mustAlloc(t, tx, byte(i))
		if err := tx.SetRoot(root); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
}
