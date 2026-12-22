package goisam

import (
	"errors"
	"iter"
	"path/filepath"
	"testing"
	"time"
)

func TestInsideUpdate(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "b.db"), &Options{NoSync: true, BusyTimeout: -1})
	must(t, err)
	defer db.Close()
	s := store[client](t, db, "clients")
	must(t, s.Insert(&client{Name: "Anna"}))

	must(t, db.Update(func(tx *Tx) error {
		must(t, s.With(tx).Insert(&client{Name: "Biel"}))
		// This would wait for itself. BusyTimeout has no limit: it must be noticed
		// right away. And it is not ErrBusy: trying again would never work.
		for _, err := range []error{
			s.Insert(&client{Name: "Carla"}),
			db.Update(func(*Tx) error { return nil }),
			db.Close(),
		} {
			wantErr(t, err, ErrNeedWith)
			if errors.Is(err, ErrBusy) {
				t.Errorf("%v is also ErrBusy", err)
			}
		}
		// This must wait for nobody, and it sees the last committed state.
		must(t, db.Check())
		if db.Stats().NumPages == 0 {
			t.Error("empty Stats")
		}
		// Reading without With would not see the changes.
		_, err := s.By("").Count()
		wantErr(t, err, ErrNeedWith)
		_, err = s.Get(1)
		wantErr(t, err, ErrNeedWith)
		for _, err := range s.All() {
			wantErr(t, err, ErrNeedWith)
		}
		// With an explicit View, or from another goroutine, it is allowed.
		must(t, db.View(func(tx *Tx) error {
			n, err := s.With(tx).By("").Count()
			if must(t, err); n != 1 {
				t.Errorf("outside the transaction %d clients are seen", n)
			}
			return nil
		}))
		done := make(chan error)
		go func() { _, err := s.Get(1); done <- err }()
		must(t, <-done)
		return nil
	}))
	n, err := s.By("").Count()
	must(t, err)
	if n != 2 {
		t.Fatalf("there are %d clients, want 2", n)
	}
	must(t, db.Check())
}

func TestBusyTimeoutDefault(t *testing.T) {
	for _, c := range []struct{ opt, want time.Duration }{{0, DefaultBusyTimeout}, {-1, -1}, {time.Second, time.Second}} {
		if got := (&Options{BusyTimeout: c.opt}).pager().BusyTimeout; got != c.want {
			t.Errorf("%v: %v, want %v", c.opt, got, c.want)
		}
	}
}

func TestUpdaterIsCleared(t *testing.T) {
	db := emptyDB(t)
	s := store[client](t, db, "clients")
	for _, f := range []func(*Tx) error{
		func(*Tx) error { return nil },
		func(tx *Tx) error { return s.With(tx).Insert(&client{}) },
		func(*Tx) error { return ErrNotFound },
		func(*Tx) error { panic("boom") },
	} {
		func() {
			defer func() { recover() }()
			db.Update(f)
		}()
		if _, err := s.By("").Count(); err != nil || db.updater.Load() != 0 {
			t.Fatal(err)
		}
	}
}

func TestGoroutineID(t *testing.T) {
	a := goroutineID()
	ch := make(chan uint64)
	go func() { ch <- goroutineID() }()
	if b := <-ch; a == 0 || b == 0 || a == b || a != goroutineID() {
		t.Fatal(a, b)
	}
}

func BenchmarkGoroutineID(b *testing.B) {
	for range b.N {
		goroutineID()
	}
}

// iter.Pull walks the iterator from another goroutine: it must be noticed there
// too that With is missing.
func TestPullInsideUpdate(t *testing.T) {
	s := joinShop(t)
	db := s.Clients.db
	first := func(seq iter.Seq2[any, error]) error {
		next, stop := iter.Pull2(seq)
		defer stop()
		_, err, _ := next()
		return err
	}
	all := func(tx *Tx) map[string]iter.Seq2[any, error] {
		clients, invoices := s.Clients, s.Invoices
		if tx != nil {
			clients, invoices = clients.With(tx), invoices.With(tx)
		}
		return map[string]iter.Seq2[any, error]{
			"All":      anySeq(clients.All()),
			"OrderBy":  anySeq(clients.OrderBy(Asc(func(c *jClient) string { return c.Name })).All()),
			"Keys":     anySeq(clients.By("").Keys()),
			"Join":     anySeq(Join(invoices.By(""), "client", clients)),
			"JoinMany": anySeq(JoinMany(clients.By(""), invoices, "client")),
		}
	}
	var kept map[string]iter.Seq2[any, error]
	must(t, db.Update(func(tx *Tx) error {
		kept = all(nil)
		for name, seq := range kept {
			if err := first(seq); !errors.Is(err, ErrNeedWith) {
				t.Errorf("%s without With: %v, want ErrNeedWith", name, err)
			}
		}
		for name, seq := range all(tx) {
			if err := first(seq); err != nil {
				t.Errorf("%s with With: %v", name, err)
			}
		}
		return nil
	}))
	// Once the Update has finished, they can be used.
	for name, seq := range kept {
		if err := first(seq); err != nil {
			t.Errorf("%s after the Update: %v", name, err)
		}
	}
}

func anySeq[T any](seq iter.Seq2[T, error]) iter.Seq2[any, error] {
	return func(yield func(any, error) bool) {
		seq(func(v T, err error) bool { return yield(v, err) })
	}
}
