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
	// Un intent fallit no ha de prendre ni alliberar el torn, ni tancar res.
	if _, err := p.BeginWrite(); !errors.Is(err, ErrBusy) {
		t.Fatalf("segon BeginWrite: %v", err)
	}
	id := mustAlloc(t, tx, 7)
	if err := tx.SetRoot(id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, root, _ := readRoot(t, p); root != id {
		t.Fatalf("arrel %d, volia %d", root, id)
	}
	tx = mustBegin(t, p)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

// Qui espera ha d'entrar quan l'altre acaba, amb límit i sense.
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
			t.Fatalf("límit %v: no ha esperat (%v)", d, err)
		case <-time.After(30 * time.Millisecond):
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-got:
			if err != nil {
				t.Fatalf("límit %v: %v", d, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("límit %v: no ha entrat mai", d)
		}
	}
}

// Stats ha de quadrar sempre amb l'estat confirmat, també amb un escriptor
// obert, després d'un rollback i en reobrir.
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
		// L'única pàgina de dades viva és l'arrel.
		if n := MetaPages + 1 + s.FreePages + s.PendingPages + s.FreelistPages; uint64(n) != s.NumPages {
			t.Fatalf("%s: no quadra: %+v", what, s)
		}
		return s
	}
	before := check("després del commit", p)
	if before.PendingPages == 0 {
		t.Fatalf("no hi ha res pendent: %+v", before)
	}
	tx = mustBegin(t, p)
	mustAlloc(t, tx, 3)
	mustAlloc(t, tx, 4)
	if s := check("amb escriptor", p); s != before {
		t.Fatalf("ha canviat sense confirmar: %+v, abans %+v", s, before)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if s := check("després del rollback", p); s.FreePages == 0 || s.PendingPages != 0 {
		t.Fatalf("les pendents ja haurien de ser lliures: %+v", s)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	check("reobert", mustOpen(t, path, nil))
}

// Els comptadors i la meta s'han de publicar alhora: Stats no ha de veure mai
// una barreja de dos commits.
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
				t.Errorf("no quadra: %+v", s)
				return
			}
		}
	}()
	defer func() { close(stop); <-done }()
	// Amb un lector obert no es reutilitza res: el fitxer creix a cada commit.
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
