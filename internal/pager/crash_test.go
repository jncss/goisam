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
	"strconv"
	"testing"
	"time"
)

// Power cut simulator. The real file plays the part of the operating system
// cache: what is written to it is seen right away, also from other Pagers.
// Separately, platter remembers what is certain to be on disk and what has been
// written since the last Sync. When the power goes out, any part of the latter
// may remain: everything, nothing, only some of the writes, or only some pieces
// of each one.

var (
	errKilled = errors.New("simulation: the process is dead")
	errIO     = errors.New("simulation: I/O error")
)

type pendingWrite struct {
	off  int64
	data []byte
	// lost: the fsync that had to secure it failed. The operating system considers
	// it clean, and no other fsync will write it again.
	lost bool
}

type platter struct {
	rng     *rand.Rand
	durable []byte
	size    int64 // visible size of the file
	pending []pendingWrite
	onOp    func() // called after each operation
}

func (pl *platter) sync(ok bool) {
	if !ok {
		for i := range pl.pending {
			pl.pending[i].lost = true
		}
		return
	}
	if n := pl.size - int64(len(pl.durable)); n > 0 {
		pl.durable = append(pl.durable, make([]byte, n)...)
	}
	var lost []pendingWrite
	for _, w := range pl.pending {
		if w.lost {
			lost = append(lost, w)
			continue
		}
		copy(pl.durable[w.off:], w.data)
		// A later write to the same place covers the one that was lost.
		lost = deleteAt(lost, w.off)
	}
	pl.pending = lost
}

func deleteAt(ws []pendingWrite, off int64) []pendingWrite {
	var out []pendingWrite
	for _, w := range ws {
		if w.off != off {
			out = append(out, w)
		}
	}
	return out
}

// powerCut returns one of the possible disk images if the power went out now.
func (pl *platter) powerCut() []byte {
	img := bytes.Clone(pl.durable)
	mode := pl.rng.Intn(5)
	grain := []int{16, 512}[pl.rng.Intn(2)]
	for _, w := range pl.pending {
		switch mode {
		case 0: // none of it arrived
			continue
		case 1: // some of the writes, in any order
			if pl.rng.Intn(2) == 0 {
				continue
			}
		}
		for at := 0; at < len(w.data); at += grain {
			if mode == 2 && pl.rng.Intn(2) == 0 || mode == 3 && pl.rng.Intn(20) == 0 {
				continue
			}
			end := min(at+grain, len(w.data))
			if need := int(w.off) + end; need > len(img) {
				img = append(img, make([]byte, need-len(img))...)
			}
			copy(img[int(w.off)+at:], w.data[at:end])
		}
	}
	return img
}

// simDisk is the disk as seen by a Pager.
type simDisk struct {
	disk
	pl *platter

	killIn int // operations left before dying (<0 = never)
	failIn int // likewise, before failing just once
}

// step returns the error that the current operation must give.
func (d *simDisk) step() error {
	if d.killIn == 0 {
		return errKilled
	}
	d.killIn--
	if d.failIn--; d.failIn == -1 {
		return errIO
	}
	return nil
}

func (d *simDisk) WriteAt(b []byte, off int64) (int, error) {
	err := d.step()
	if err == errKilled {
		return 0, err
	}
	if err != nil { // part of it may have been written, or even all of it
		b = b[:[]int{0, len(b) / 2, len(b)}[d.pl.rng.Intn(3)]]
	}
	if _, e := d.disk.WriteAt(b, off); e != nil {
		panic(e)
	}
	d.pl.pending = append(d.pl.pending, pendingWrite{off: off, data: bytes.Clone(b)})
	d.pl.size = max(d.pl.size, off+int64(len(b)))
	d.pl.onOp()
	return len(b), err
}

func (d *simDisk) Truncate(size int64) error {
	if err := d.step(); err != nil {
		return err
	}
	if size < d.pl.size {
		// What was at the end may show up again after a cut, but nothing must be read
		// from there any more.
		d.pl.pending = slices.DeleteFunc(d.pl.pending, func(w pendingWrite) bool { return w.off >= size })
	}
	d.pl.size = size
	return d.disk.Truncate(size)
}

func (d *simDisk) Sync() error {
	err := d.step()
	if err == errKilled {
		return err
	}
	d.pl.onOp()
	d.pl.sync(err == nil)
	return err
}

type pages map[PageID]byte

// crashSim is a database with one or two Pagers and the history of its commits.
type crashSim struct {
	t       *testing.T
	rng     *rand.Rand
	dir     string
	files   int
	path    string
	opts    Options
	pl      *platter
	ps      []*Pager
	ds      []*simDisk
	history map[uint64]pages // states that can be found after a cut
	acked   uint64           // last commit that returned nil: it cannot be lost
	cuts    int
}

func (s *crashSim) newPath() string {
	s.files++
	return filepath.Join(s.dir, fmt.Sprint(s.files, ".db"))
}

// openPager opens (or reopens) Pager i.
func (s *crashSim) openPager(i int) {
	s.t.Helper()
	o := s.opts
	o.wrap = func(d disk) disk {
		s.ds[i] = &simDisk{disk: d, pl: s.pl, killIn: -1, failIn: -1}
		return s.ds[i]
	}
	p, err := Open(s.path, &o)
	if err != nil {
		s.t.Fatalf("reopening after dying: %v", err)
	}
	s.ps[i] = p
	s.look(p)
}

// look checks what a newly opened Pager sees and returns its txid.
func (s *crashSim) look(p *Pager) uint64 {
	s.t.Helper()
	r, err := p.BeginRead()
	if err != nil {
		s.t.Fatal(err)
	}
	defer r.Close()
	want, ok := s.history[r.TxID()]
	if !ok || r.TxID() < s.acked {
		s.t.Fatalf("transaction %d was opened; the last committed one is %d", r.TxID(), s.acked)
	}
	for id, v := range want {
		b, err := r.Read(id)
		if err != nil {
			s.t.Fatalf("transaction %d (committed %d): %v", r.TxID(), s.acked, err)
		}
		if !bytes.Equal(b[PageHeader:], filled(len(b)-PageHeader, v)) {
			s.t.Fatalf("transaction %d: page %d does not have its content", r.TxID(), id)
		}
	}
	st := p.Stats()
	if n := MetaPages + len(want) + st.FreePages + st.PendingPages + st.FreelistPages; uint64(n) != st.NumPages {
		s.t.Fatalf("transaction %d: lost pages: %d of %+v", r.TxID(), n, st)
	}
	return r.TxID()
}

// checkCut opens a copy of the disk as it would be if the power went out now.
func (s *crashSim) checkCut() (path string, txid uint64) {
	s.t.Helper()
	s.cuts++
	path = s.newPath()
	if err := os.WriteFile(path, s.pl.powerCut(), 0o600); err != nil {
		s.t.Fatal(err)
	}
	p, err := Open(path, &Options{NoSync: true})
	if err != nil {
		s.t.Fatalf("power cut (committed %d): %v", s.acked, err)
	}
	txid = s.look(p)
	p.Close()
	return path, txid
}

// kill leaves the locks and the descriptors as when a process dies.
func (s *crashSim) kill(i int) {
	p := s.ps[i]
	if p.shared != nil {
		p.shared.die()
	}
	p.f.Close()
}

// powerLoss really cuts the power and goes on with what is left on disk.
func (s *crashSim) powerLoss() {
	for i := range s.ps {
		s.kill(i)
	}
	path, txid := s.checkCut()
	s.boot(path, txid)
}

func (s *crashSim) boot(path string, txid uint64) {
	b, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatal(err)
	}
	s.path = path
	s.history = map[uint64]pages{txid: s.history[txid]}
	s.acked = txid
	s.pl = &platter{rng: s.rng, durable: b, size: int64(len(b)), onOp: func() {
		if s.rng.Intn(8) == 0 {
			path, _ := s.checkCut()
			os.Remove(path)
		}
	}}
	for i := range s.ps {
		s.openPager(i)
	}
}

func (s *crashSim) commit(i int) {
	p, d := s.ps[i], s.ds[i]
	tx := mustBegin(s.t, p)
	cur, ok := s.history[tx.TxID()-1]
	if !ok {
		s.t.Fatalf("the writer starts from transaction %d", tx.TxID()-1)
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
	for range 1 + s.rng.Intn(6) {
		v := byte(s.rng.Intn(256))
		next[mustAlloc(s.t, tx, v)] = v
	}
	txid := tx.TxID()
	s.history[txid] = next
	ops := 2*len(next) + 6
	switch s.rng.Intn(6) {
	case 0:
		d.killIn = s.rng.Intn(ops)
	case 1:
		d.failIn = s.rng.Intn(ops)
	}
	var err error
	if s.rng.Intn(2) == 0 { // a part, before the commit
		if err = tx.Spill(); err == nil {
			for id := range next {
				if _, old := cur[id]; !old && s.rng.Intn(4) == 0 {
					if err := tx.Free(id); err != nil {
						s.t.Fatal(err)
					}
					delete(next, id)
				}
			}
			for range s.rng.Intn(4) {
				v := byte(s.rng.Intn(256))
				next[mustAlloc(s.t, tx, v)] = v
			}
		}
	}
	if s.rng.Intn(8) == 0 && d.killIn != 0 && p.failed == nil {
		if err := tx.Rollback(); err != nil {
			s.t.Fatal(err)
		}
		delete(s.history, txid)
		d.killIn, d.failIn = -1, -1
		return
	}
	if e := tx.Commit(); err != nil && e != err {
		s.t.Fatalf("after Spill failed (%v), Commit gives %v", err, e)
	} else {
		err = e
	}
	dead := d.killIn == 0
	d.killIn, d.failIn = -1, -1
	switch {
	case err == nil && p.meta.TxID != txid && maps.Equal(cur, next):
		delete(s.history, txid) // everything created has been freed: nothing to commit
	case err == nil:
		s.acked = txid
		for k := range s.history {
			if k < txid {
				delete(s.history, k)
			}
		}
	case dead:
		s.kill(i)
		s.openPager(i)
	case p.failed != nil:
		// It is not known whether it was committed: it has to be reopened.
		if _, err := p.BeginWrite(); !errors.Is(err, ErrFailed) {
			s.t.Fatal(err)
		}
		if err := p.Close(); err != nil {
			s.t.Fatal(err)
		}
		s.openPager(i)
	default:
		// It was discarded completely, and the Pager must be able to go on.
		delete(s.history, txid)
	}
}

// found are seeds that found a bug, by shared.
var found = map[bool][]int64{
	// A torn meta page of a commit that failed, and a new commit with the same
	// txid, also torn, made up a valid meta that was of neither (secureMeta).
	false: {116668},
}

// firstSeed is where the simulators begin: with GOISAM_SEED, several processes
// can each try different cases.
func firstSeed() int64 {
	n, _ := strconv.ParseInt(os.Getenv("GOISAM_SEED"), 10, 64)
	return n
}

func TestPowerLoss(t *testing.T) {
	for _, shared := range []bool{false, true} {
		if shared && sharedSupported() != nil {
			continue
		}
		t.Run(fmt.Sprint("shared=", shared), func(t *testing.T) {
			seeds, cuts := int64(40), 0
			if s := os.Getenv("GOISAM_STRESS"); s != "" {
				seeds = 1 << 40
			}
			// Cases that have failed: they always run.
			for _, seed := range found[shared] {
				t.Run(fmt.Sprint(seed), func(t *testing.T) { cuts += runPowerLoss(t, seed, shared) })
			}
			limit, _ := time.ParseDuration(os.Getenv("GOISAM_STRESS"))
			start := time.Now()
			for seed := firstSeed(); seed < firstSeed()+seeds && (limit == 0 || time.Since(start) < limit) && !t.Failed(); seed++ {
				t.Run(fmt.Sprint(seed), func(t *testing.T) { cuts += runPowerLoss(t, seed, shared) })
			}
			t.Logf("%d power cuts", cuts)
		})
	}
}

func runPowerLoss(t *testing.T, seed int64, shared bool) int {
	rng := rand.New(rand.NewSource(seed))
	s := &crashSim{
		t: t, rng: rng, dir: t.TempDir(),
		opts:    Options{Shared: shared, CachePages: []int{0, 3, -1}[seed%3], TxPages: 1, BusyTimeout: 5 * time.Second},
		history: map[uint64]pages{0: {}},
	}
	n := 1
	if shared {
		n = 2
	}
	s.ps, s.ds = make([]*Pager, n), make([]*simDisk, n)
	path := s.newPath()
	p := mustCreate(t, path, &Options{PageSize: 512, NoSync: true})
	p.Close()
	s.boot(path, 0)
	defer func() {
		for i := range s.ps {
			s.kill(i)
		}
	}()
	for range 60 {
		switch rng.Intn(12) {
		case 0:
			s.powerLoss()
		case 1:
			i := rng.Intn(n)
			s.kill(i)
			s.openPager(i)
		default:
			s.commit(rng.Intn(n))
		}
	}
	return s.cuts
}
