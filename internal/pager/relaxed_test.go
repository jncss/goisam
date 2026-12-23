package pager

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

// relaxedDisk is a simDisk whose Sync takes a while: during is called halfway,
// and what is written then may be lost even if the Sync ends well.
type relaxedDisk struct {
	simDisk
	during func()
}

func (d *relaxedDisk) Sync() error {
	if d.during == nil {
		return d.simDisk.Sync()
	}
	pl := d.pl
	err := d.step()
	if err == errKilled {
		return err
	}
	before, size := pl.pending, pl.size
	pl.pending = nil
	f := d.during
	d.during = nil
	merged := func() []pendingWrite { return append(slices.Clone(before), pl.pending...) }
	onOp := pl.onOp
	pl.onOp = func() { // a power cut can lose the old ones too
		after := pl.pending
		pl.pending = merged()
		onOp()
		pl.pending = after
	}
	f()
	pl.onOp = onOp
	after, sizeAfter := pl.pending, pl.size
	pl.pending, pl.size = before, size
	pl.sync(err == nil)
	pl.pending, pl.size = append(pl.pending, after...), sizeAfter
	return err
}

// relaxedSim checks, against the history of commits, that after a cut there is
// always one of them, whole, and not older than the last one that was synced.
type relaxedSim struct {
	crashSim
	d       *relaxedDisk
	p       *Pager
	tx      *WriteTx // the one that is half done
	readers []relaxedReader
	lost    int // commits undone by a cut
	groups  int // flushes of more than one commit
}

func (s *relaxedSim) group() bool { return s.opts.SyncEvery == 0 }

// seen notes that somebody has been able to look at txid: with group commit, no
// cut can undo it any more. If nobody has written since the file was opened, it
// is not known whether it is on disk.
func (s *relaxedSim) seen(txid uint64) {
	if s.group() && s.p.durable != unknownTxID {
		s.acked = max(s.acked, txid)
	}
}

type relaxedReader struct {
	r    *ReadTx
	want pages
}

func (s *relaxedSim) open() {
	s.t.Helper()
	o := s.opts
	o.wrap = func(d disk) disk {
		s.d = &relaxedDisk{simDisk: simDisk{disk: d, pl: s.pl, killIn: -1, failIn: -1}}
		return s.d
	}
	p, err := Open(s.path, &o)
	if err != nil {
		s.t.Fatalf("reopening: %v", err)
	}
	s.p = p
	txid := s.look(p)
	// What it sees may not be on disk yet, if only the process has died: a power
	// cut can still lead to an older one.
	for k := range s.history {
		if k > txid {
			delete(s.history, k)
			s.lost++
		}
	}
}

func (s *relaxedSim) stop() {
	s.readers, s.tx = nil, nil
	s.p.relaxed.stopTimer()
	s.p.f.Close()
}

func (r *relaxed) stopTimer() {
	r.commit.Lock()
	defer r.commit.Unlock()
	if r.timer != nil {
		r.timer.Stop()
	}
}

func (s *relaxedSim) cut(b []byte, size int64) {
	s.pl = &platter{rng: s.rng, durable: b, size: size, onOp: func() {
		if s.rng.Intn(20) == 0 {
			path, _ := s.checkCut()
			os.Remove(path)
		}
	}}
	s.open()
}

func (s *relaxedSim) powerLoss() {
	s.stop()
	path, txid := s.checkCut()
	s.acked = txid
	b, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatal(err)
	}
	s.path = path
	s.cut(b, int64(len(b)))
}

// restart is the death of the process: what it wrote is there, but the file
// starts from the last durable meta, or from the one that was being written.
func (s *relaxedSim) restart() {
	s.stop()
	s.open()
}

// broken reopens the file after an error that makes the Pager unusable.
func (s *relaxedSim) broken() {
	if s.tx != nil {
		s.tx.Rollback()
		s.tx = nil
	}
	if _, err := s.p.BeginWrite(); !errors.Is(err, ErrFailed) {
		s.t.Fatal(err)
	}
	if err := s.p.Close(); !s.group() && !errors.Is(err, ErrFailed) || s.group() && err != nil {
		s.t.Fatalf("Close does not tell that there are commits that have been lost: %v", err)
	}
	s.readers = nil
	s.open()
}

// sync is a flush, with commits meanwhile.
func (s *relaxedSim) sync() {
	m := s.p.meta.TxID
	if s.p.durable != unknownTxID && m > s.p.durable+1 {
		s.groups++
	}
	if s.p.durable != unknownTxID && s.p.durable != m && s.p.durable%2 == m%2 {
		s.history[m+1] = s.history[m] // the flush changes its number
		m++
	}
	alive := true
	if s.tx == nil && s.rng.Intn(2) == 0 {
		n := s.rng.Intn(6)
		s.d.during = func() {
			for range n {
				if alive = s.commit(nil); !alive {
					return
				}
			}
		}
	}
	switch s.rng.Intn(8) {
	case 0:
		s.d.killIn = s.rng.Intn(4)
	case 1:
		s.d.failIn = s.rng.Intn(4)
	}
	var err error
	if want := m; s.group() { // whoever made this commit is waiting for it
		if s.p.durable != unknownTxID && s.rng.Intn(4) == 0 {
			want = s.p.durable + uint64(s.rng.Intn(int(m-s.p.durable)+1))
			if want == s.p.durable {
				m = want // there is nothing to wait for
			}
		}
		err = s.p.settle(want)
	} else {
		err = s.p.Sync()
	}
	dead := s.d.killIn == 0
	s.d.killIn, s.d.failIn, s.d.during = -1, -1, nil
	switch {
	case dead && err != nil:
		s.restart()
	case s.p.failed != nil:
		s.broken()
	case err != nil:
		s.t.Fatal(err)
	default:
		if s.p.durable != unknownTxID {
			if s.p.durable < m {
				s.t.Fatalf("Sync has left %d as durable, and %d was committed", s.p.durable, m)
			}
			s.acked = s.p.durable
		}
	}
}

// commit makes one commit, and calls halfway, if it is not nil, before it ends.
// It returns false if the disk is dead.
func (s *relaxedSim) commit(halfway func()) bool {
	p := s.p
	tx, err := p.BeginWrite()
	if err != nil {
		if p.failed != nil {
			return false
		}
		s.t.Fatal(err)
	}
	s.tx = tx
	defer func() { s.tx = nil }()
	base := p.meta.TxID
	cur, ok := s.history[base]
	if !ok {
		s.t.Fatalf("the writer starts from transaction %d", base)
	}
	next := maps.Clone(cur)
	for id := range cur {
		if s.rng.Intn(3) == 0 {
			if err := tx.Free(id); err != nil {
				s.t.Fatal(err)
			}
			delete(next, id)
		}
	}
	add := func() {
		for range 1 + s.rng.Intn(4) {
			v := byte(s.rng.Intn(256))
			next[mustAlloc(s.t, tx, v)] = v
		}
	}
	add()
	if s.rng.Intn(3) == 0 {
		tx.Spill() // if it fails, so will Commit
		add()
	}
	if halfway != nil {
		halfway()
		if s.p != p { // it has been reopened
			return true
		}
	}
	if s.rng.Intn(8) == 0 {
		tx.restore() // as Rollback, without waiting
		tx.finish()
		return s.d.killIn != 0
	}
	before := p.meta.TxID
	// With group commit, whoever has made it waits for its flush, which is s.sync.
	if s.group() {
		_, err = tx.enter()
	} else {
		err = tx.Commit()
	}
	if err != nil {
		return s.d.killIn != 0 && p.failed == nil // discarded
	}
	if p.meta.TxID != before+1 {
		s.t.Fatalf("after %d comes %d", before, p.meta.TxID)
	}
	s.history[p.meta.TxID] = next
	next, st := s.history[p.visibleTxID()], p.Stats()
	if n := MetaPages + len(next) + st.FreePages + st.PendingPages + st.FreelistPages; uint64(n) != st.NumPages {
		s.t.Fatalf("after committing %d: lost pages: %d of %+v", p.meta.TxID, n, st)
	}
	return true
}

// read opens readers, checks those that are open and closes some.
func (s *relaxedSim) read() {
	if len(s.readers) < 4 {
		r, err := s.p.BeginRead()
		if err != nil {
			s.t.Fatal(err)
		}
		want, ok := s.history[r.TxID()]
		if !ok {
			s.t.Fatalf("a reader sees transaction %d", r.TxID())
		}
		if s.group() && s.p.durable != unknownTxID && r.TxID() != s.p.durable {
			s.t.Fatalf("a reader sees %d, and what is on disk is %d", r.TxID(), s.p.durable)
		}
		s.seen(r.TxID())
		s.readers = append(s.readers, relaxedReader{r, want})
	}
	for _, x := range s.readers {
		for id, v := range x.want {
			b, err := x.r.Read(id)
			if err != nil {
				s.t.Fatalf("reader of %d, page %d: %v", x.r.TxID(), id, err)
			}
			if !bytes.Equal(b[PageHeader:], filled(len(b)-PageHeader, v)) {
				s.t.Fatalf("reader of %d: page %d has been reused", x.r.TxID(), id)
			}
		}
	}
	if len(s.readers) > 0 && s.rng.Intn(2) == 0 {
		i := s.rng.Intn(len(s.readers))
		s.readers[i].r.Close()
		s.readers = slices.Delete(s.readers, i, i+1)
	}
}

func (p *Pager) visibleTxID() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	m, _ := p.visible()
	return m.TxID
}

func runRelaxed(t *testing.T, seed int64, every time.Duration) (cuts, lost, groups int) {
	rng := rand.New(rand.NewSource(seed))
	s := &relaxedSim{crashSim: crashSim{
		t: t, rng: rng, dir: t.TempDir(),
		opts:    Options{SyncEvery: every, CachePages: []int{0, 3, -1}[seed%3], TxPages: 1, BusyTimeout: 5 * time.Second},
		history: map[uint64]pages{0: {}},
	}}
	s.path = s.newPath()
	mustCreate(t, s.path, &Options{PageSize: 512, NoSync: true}).Close()
	b, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	s.cut(b, int64(len(b)))
	defer func() { s.stop() }()
	for range 150 {
		switch k := rng.Intn(40); {
		case k == 0:
			s.powerLoss()
		case k == 1:
			s.restart()
		case k == 2: // a normal end loses nothing
			last, wrote := s.p.meta.TxID, s.p.durable != unknownTxID
			for _, x := range s.readers {
				x.r.Close()
			}
			want := s.history[last]
			s.history[last+1] = want // if the last flush changes its number
			if err := s.p.Close(); err != nil {
				t.Fatal(err)
			}
			s.readers = nil
			if wrote { // otherwise it only promises what it promised before
				s.acked = last
			}
			s.open()
		case k < 9:
			s.sync()
		case k < 12:
			s.commit(s.sync) // a flush in the middle of a transaction
		case k < 18:
			s.read()
		case k < 20: // a disk error in a commit
			s.d.failIn = rng.Intn(6)
			s.commit(nil)
			s.d.failIn = -1
			if s.p.failed != nil {
				s.broken()
			}
		default:
			s.commit(nil)
		}
	}
	return s.cuts, s.lost, s.groups
}

func TestPowerLossRelaxed(t *testing.T) { testRelaxed(t, time.Hour) }

// TestPowerLossGroup is the same with group commit, where only what somebody
// still waits for can be lost: commits that have not returned.
func TestPowerLossGroup(t *testing.T) { testRelaxed(t, 0) }

func testRelaxed(t *testing.T, every time.Duration) {
	seeds, cuts, lost, groups := int64(60), 0, 0, 0
	limit, _ := time.ParseDuration(os.Getenv("GOISAM_STRESS"))
	if limit > 0 {
		seeds = 1 << 40
	}
	start := time.Now()
	for seed := firstSeed(); seed < firstSeed()+seeds && (limit == 0 || time.Since(start) < limit) && !t.Failed(); seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			c, l, g := runRelaxed(t, seed, every)
			cuts, lost, groups = cuts+c, lost+l, groups+g
		})
	}
	t.Logf("%d power cuts, %d commits lost, %d groups", cuts, lost, groups)
	if lost == 0 || groups == 0 {
		t.Error("it has never lost anything: the simulation proves nothing")
	}
}

// Many commits of the same few pages do not make the file grow.
func TestRelaxedReuse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	p := mustCreate(t, path, &Options{SyncEvery: time.Hour})
	defer p.Close()
	var last PageID
	for range 2000 {
		tx := mustBegin(t, p)
		if last != 0 {
			if err := tx.Free(last); err != nil {
				t.Fatal(err)
			}
		}
		last = mustAlloc(t, tx, 7)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	if st := p.Stats(); st.NumPages > 20 {
		t.Errorf("one page takes %+v", st)
	}
}

// The flushes come on their own, Close makes the last one, and a commit waits
// when there is too much without fsync.
func TestRelaxedFlushes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	commit := func(p *Pager) uint64 {
		tx := mustBegin(t, p)
		mustAlloc(t, tx, 1)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return p.Stats().TxID
	}
	p := mustCreate(t, path, &Options{SyncEvery: 5 * time.Millisecond})
	id := commit(p)
	for start := time.Now(); p.durableTxID() < id || p.durableTxID() == unknownTxID; time.Sleep(time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatal("the flush does not come")
		}
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	p = mustOpen(t, path, &Options{SyncEvery: time.Hour})
	p.relaxed.limit = 10
	for range 30 {
		commit(p)
	}
	if n := len(p.relaxed.fresh); n >= 10 {
		t.Errorf("%d pages without fsync", n)
	}
	id = commit(p)
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p = mustOpen(t, path, nil)
	defer p.Close()
	if got := p.Stats().TxID; got < id {
		t.Errorf("Close has lost commits: %d of %d", got, id)
	}
	if _, err := Open(path, &Options{SyncEvery: 1, Shared: true}); !errors.Is(err, errRelaxedShared) {
		t.Error(err)
	}
}

// Everything at once, for the race detector.
func TestRelaxedConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	p := mustCreate(t, path, &Options{SyncEvery: 100 * time.Microsecond, CachePages: 4})
	var wg sync.WaitGroup
	var mu sync.Mutex
	var cur PageID
	n := 0
	for range 4 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 300 {
				tx, err := p.BeginWrite()
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				old := cur
				mu.Unlock()
				if old != 0 {
					tx.Free(old)
				}
				id, buf, err := tx.Alloc()
				if err != nil {
					t.Error(err)
				}
				buf[PageHeader+4] = 9
				tx.SetRoot(id)
				mu.Lock()
				cur = id
				n++
				mu.Unlock()
				if err := tx.Commit(); err != nil {
					t.Error(err)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			for i := range 300 {
				r, err := p.BeginRead()
				if err != nil {
					t.Error(err)
					return
				}
				if r.Root() != 0 {
					if b, err := r.Read(r.Root()); err != nil || b[PageHeader+4] != 9 {
						t.Error("reading while it writes:", err)
					}
				}
				r.Close()
				if i%50 == 0 {
					if err := p.Sync(); err != nil {
						t.Error(err)
					}
				}
				p.Stats()
			}
		}()
	}
	wg.Wait()
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p = mustOpen(t, path, nil)
	defer p.Close()
	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Root() != cur {
		t.Errorf("the root is %d and should be %d", r.Root(), cur)
	}
}
