package goisam

import (
	"path/filepath"
	"testing"
	"time"
)

func TestInsideUpdate(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "b.db"), &Options{NoSync: true, BusyTimeout: 20 * time.Millisecond})
	must(t, err)
	defer db.Close()
	s := store[client](t, db, "clients")
	must(t, s.Insert(&client{Nom: "Anna"}))

	must(t, db.Update(func(tx *Tx) error {
		must(t, s.With(tx).Insert(&client{Nom: "Biel"}))
		// Això s'esperaria a si mateix.
		wantErr(t, s.Insert(&client{Nom: "Carla"}), ErrBusy)
		wantErr(t, db.Update(func(*Tx) error { return nil }), ErrBusy)
		wantErr(t, db.Close(), ErrBusy)
		// Això no ha d'esperar ningú, i veu l'últim estat confirmat.
		must(t, db.Check())
		if db.Stats().NumPages == 0 {
			t.Error("Stats buit")
		}
		n, err := s.By("").Count()
		must(t, err)
		if n != 1 {
			t.Errorf("fora de la transacció es veuen %d clients", n)
		}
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
