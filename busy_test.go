package goisam

import (
	"path/filepath"
	"testing"
	"time"
)

func TestInsideUpdate(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "b.db"), &Options{NoSync: true, BusyTimeout: -1})
	must(t, err)
	defer db.Close()
	s := store[client](t, db, "clients")
	must(t, s.Insert(&client{Nom: "Anna"}))

	must(t, db.Update(func(tx *Tx) error {
		must(t, s.With(tx).Insert(&client{Nom: "Biel"}))
		// Això s'esperaria a si mateix. BusyTimeout no té límit: s'ha de veure
		// de seguida.
		wantErr(t, s.Insert(&client{Nom: "Carla"}), ErrBusy)
		wantErr(t, s.Insert(&client{Nom: "Carla"}), ErrNeedWith)
		wantErr(t, db.Update(func(*Tx) error { return nil }), ErrBusy)
		wantErr(t, db.Close(), ErrBusy)
		// Això no ha d'esperar ningú, i veu l'últim estat confirmat.
		must(t, db.Check())
		if db.Stats().NumPages == 0 {
			t.Error("Stats buit")
		}
		// Llegir sense With no veuria els canvis.
		_, err := s.By("").Count()
		wantErr(t, err, ErrNeedWith)
		_, err = s.Get(1)
		wantErr(t, err, ErrNeedWith)
		for _, err := range s.All() {
			wantErr(t, err, ErrNeedWith)
		}
		// Amb un View explícit, o des d'una altra goroutine, sí que es pot.
		must(t, db.View(func(tx *Tx) error {
			n, err := s.With(tx).By("").Count()
			if must(t, err); n != 1 {
				t.Errorf("fora de la transacció es veuen %d clients", n)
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
		t.Fatalf("hi ha %d clients, en volia 2", n)
	}
	must(t, db.Check())
}

func TestBusyTimeoutDefault(t *testing.T) {
	for _, c := range []struct{ opt, want time.Duration }{{0, DefaultBusyTimeout}, {-1, -1}, {time.Second, time.Second}} {
		if got := (&Options{BusyTimeout: c.opt}).pager().BusyTimeout; got != c.want {
			t.Errorf("%v: %v, volia %v", c.opt, got, c.want)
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
		func(*Tx) error { panic("pum") },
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
