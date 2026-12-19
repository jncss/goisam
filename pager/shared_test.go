//go:build linux

package pager

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"testing"
	"time"
)

// Dos Open d'un mateix procés es comporten com dos processos, perquè els
// bloquejos són de cada Open.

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
		t.Fatalf("exclusiu amb compartits oberts: %v", err)
	}
	if _, err := Create(path, sharedOpts(512)); !errors.Is(err, os.ErrExist) {
		t.Fatalf("Create sobre un que existeix: %v", err)
	}
	a.Close()
	b.Close()
	c := mustOpen(t, path, nil)
	if _, err := Open(path, sharedOpts(0)); !errors.Is(err, ErrLocked) {
		t.Fatalf("compartit amb un exclusiu obert: %v", err)
	}
	c.Close()
	ents, err := os.ReadDir(path[:len(path)-len("/test.db")])
	if err != nil || len(ents) != 2 {
		t.Fatalf("hi ha d'haver el fitxer i el de lectors: %v %v", ents, err)
	}
	if err := os.WriteFile(path+ReadersSuffix, []byte("una altra cosa"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, sharedOpts(0)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("fitxer de lectors estrany: %v", err)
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
		t.Fatalf("segon escriptor: %v", err)
	}
	r, err := b.BeginRead() // llegir no espera ningú
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	for i := range 20 { // l'ErrBusy no ha deixat cap bloqueig
		replaceRoot(t, []*Pager{a, b}[i%2], byte(i))
	}
	if got := a.Stats(); got != func() Stats { s := b.Stats(); s.CachePages = got.CachePages; return s }() {
		t.Fatalf("estats diferents: %+v %+v", got, b.Stats())
	}
}

// Un procés que escriu sense parar no ha de deixar els altres sense torn.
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
			time.Sleep(3 * time.Millisecond) // com si esperés el disc
			tx.Rollback()
		}
	}()
	t0 := time.Now()
	for range 20 {
		time.Sleep(time.Millisecond) // que l'altre ja torni a tenir el torn
		replaceRoot(t, b, 1)
	}
	d := time.Since(t0)
	close(stop)
	<-done
	t.Logf("20 commits: %v", d)
	if d > time.Second {
		t.Fatalf("20 commits han trigat %v", d)
	}
}

// Una casella d'un procés mort no ha de retenir pàgines, i s'ha de reutilitzar.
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
		t.Fatalf("el lector viu només reté %d pàgines", n)
	}
	// Morir és això: el sistema operatiu tanca els fitxers i ningú no neteja res.
	dead.shared.f.Close()
	dead.f.Close()
	replaceRoot(t, a, 2)
	if n := a.Stats().PendingPages; n > 5 {
		t.Fatalf("un lector mort reté %d pàgines", n)
	}
	b := mustOpen(t, path, sharedOpts(0))
	if b.shared.slot != dead.shared.slot {
		t.Fatalf("casella %d, volia %d", b.shared.slot, dead.shared.slot)
	}
	noRetention := func(what string) {
		t.Helper()
		for i := range 20 {
			replaceRoot(t, a, byte(i))
		}
		if n := a.Stats().PendingPages; n > 5 {
			t.Fatalf("%s: es retenen %d pàgines", what, n)
		}
	}
	noRetention("casella heretada") // no n'ha d'heretar el lector
	r, err := b.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	noRetention("lector tancat")
}

// Si BeginWrite falla, ha de deixar anar el torn de tots els processos.
func TestSharedFailedBeginWrite(t *testing.T) {
	path := tmpPath(t)
	a := mustCreate(t, path, sharedOpts(512))
	b := mustOpen(t, path, sharedOpts(0))
	replaceRoot(t, a, 1)
	replaceRoot(t, b, 2)
	replaceRoot(t, b, 3)
	flipByte(t, path, int64(b.meta.Freelist)*512+100)
	if _, err := a.BeginWrite(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("llista de lliures malmesa: %v", err)
	}
	replaceRoot(t, b, 4) // la té en memòria: no l'ha de rellegir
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
	marshalFreelist(page, []freeRun{{99, []PageID{2}}})
	sealPage(id, page)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, nil); !errors.Is(err, ErrCorrupt) {
		t.Fatal(err)
	}
}

// Si un escriptor mor a mig commit, els altres continuen des de la meta anterior.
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
	for range 30 { // pàgines lliures i noves, que es queden a mig escriure
		id, buf, err := tx.Alloc()
		if err != nil {
			t.Fatal(err)
		}
		fill(buf, 0xEE)
		if _, err := dead.f.WriteAt(buf, int64(id)*512); err != nil {
			t.Fatal(err)
		}
	}
	dead.shared.f.Close()
	dead.f.Close()
	for i := range 10 {
		replaceRoot(t, a, byte(100+i))
		if _, _, b := readRoot(t, a); !sameBody(b, filled(512, byte(100+i))) {
			t.Fatal("contingut incorrecte")
		}
	}
	a.Close()
	mustOpen(t, path, nil)
}

// Diversos Pager fan commits i tenen snapshots oberts alhora: cada lector ha de
// veure sempre el que hi havia quan va començar, i no s'ha de perdre cap pàgina.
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
	live := map[PageID]byte{} // pàgines vives de l'última versió

	verify := func(s snap) {
		t.Helper()
		for id, v := range s.pages {
			b, err := s.r.Read(id)
			if err != nil || !bytes.Equal(b[PageHeader:], filled(512-PageHeader, v)) {
				t.Fatalf("snapshot %d: la pàgina %d no és la seva (%v)", s.r.TxID(), id, err)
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
					t.Fatalf("pas %d: l'escriptor no veu la pàgina %d (%v)", step, id, err)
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
				t.Fatalf("pas %d: pàgines perdudes: %d de %+v", step, n, s)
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
