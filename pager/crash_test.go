package pager

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

// Simulador de talls de corrent. El fitxer de debò fa de memòria cau del sistema
// operatiu: el que s'hi escriu es veu de seguida, també des d'altres Pager. A
// part, platter recorda què hi ha segur al disc i què s'ha escrit després de
// l'últim Sync. Quan se'n va la llum, d'això últim en queda una part qualsevol:
// tot, res, només algunes escriptures o només alguns trossos de cada una.

var (
	errKilled = errors.New("simulació: el procés ha mort")
	errIO     = errors.New("simulació: error d'E/S")
)

type pendingWrite struct {
	off  int64
	data []byte
	// lost: l'fsync que l'havia d'assegurar va fallar. El sistema operatiu la
	// dona per neta, i cap altre fsync no la tornarà a escriure.
	lost bool
}

type platter struct {
	rng     *rand.Rand
	durable []byte
	size    int64 // mida visible del fitxer
	pending []pendingWrite
	onOp    func() // es crida després de cada operació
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
		// Una escriptura posterior al mateix lloc tapa la que s'havia perdut.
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

// powerCut retorna una de les imatges del disc possibles si ara se'n va la llum.
func (pl *platter) powerCut() []byte {
	img := bytes.Clone(pl.durable)
	mode := pl.rng.Intn(5)
	grain := []int{16, 512}[pl.rng.Intn(2)]
	for _, w := range pl.pending {
		switch mode {
		case 0: // no n'ha arribat res
			continue
		case 1: // algunes escriptures, en qualsevol ordre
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

// simDisk és el disc vist per un Pager.
type simDisk struct {
	disk
	pl *platter

	killIn int // operacions que falten per morir (<0 = mai)
	failIn int // ídem per fallar un sol cop
}

// step retorna l'error que ha de donar l'operació actual.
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
	if err != nil { // s'ha pogut escriure una part, o fins i tot tot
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
		// El que hi havia al final pot tornar a sortir després d'un tall, però ja no
		// s'ha de poder llegir res d'allà.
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

// crashSim és una base de dades amb un o dos Pager i la història dels commits.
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
	history map[uint64]pages // estats que es poden trobar després d'un tall
	acked   uint64           // últim commit que ha retornat nil: no es pot perdre
	cuts    int
}

func (s *crashSim) newPath() string {
	s.files++
	return filepath.Join(s.dir, fmt.Sprint(s.files, ".db"))
}

// openPager obre (o reobre) el Pager i.
func (s *crashSim) openPager(i int) {
	s.t.Helper()
	o := s.opts
	o.wrap = func(d disk) disk {
		s.ds[i] = &simDisk{disk: d, pl: s.pl, killIn: -1, failIn: -1}
		return s.ds[i]
	}
	p, err := Open(s.path, &o)
	if err != nil {
		s.t.Fatalf("reobrint després de morir: %v", err)
	}
	s.ps[i] = p
	s.look(p)
}

// look comprova el que veu un Pager acabat d'obrir i retorna el seu txid.
func (s *crashSim) look(p *Pager) uint64 {
	s.t.Helper()
	r, err := p.BeginRead()
	if err != nil {
		s.t.Fatal(err)
	}
	defer r.Close()
	want, ok := s.history[r.TxID()]
	if !ok || r.TxID() < s.acked {
		s.t.Fatalf("s'ha obert la transacció %d; l'última confirmada és la %d", r.TxID(), s.acked)
	}
	for id, v := range want {
		b, err := r.Read(id)
		if err != nil {
			s.t.Fatalf("transacció %d (confirmada %d): %v", r.TxID(), s.acked, err)
		}
		if !bytes.Equal(b[PageHeader:], filled(len(b)-PageHeader, v)) {
			s.t.Fatalf("transacció %d: la pàgina %d no té el seu contingut", r.TxID(), id)
		}
	}
	st := p.Stats()
	if n := MetaPages + len(want) + st.FreePages + st.PendingPages + st.FreelistPages; uint64(n) != st.NumPages {
		s.t.Fatalf("transacció %d: pàgines perdudes: %d de %+v", r.TxID(), n, st)
	}
	return r.TxID()
}

// checkCut obre una còpia del disc tal com quedaria si ara se n'anés la llum.
func (s *crashSim) checkCut() (path string, txid uint64) {
	s.t.Helper()
	s.cuts++
	path = s.newPath()
	if err := os.WriteFile(path, s.pl.powerCut(), 0o600); err != nil {
		s.t.Fatal(err)
	}
	p, err := Open(path, &Options{NoSync: true})
	if err != nil {
		s.t.Fatalf("tall de corrent (confirmada %d): %v", s.acked, err)
	}
	txid = s.look(p)
	p.Close()
	return path, txid
}

// kill deixa els bloquejos i els descriptors com quan mor un procés.
func (s *crashSim) kill(i int) {
	p := s.ps[i]
	if p.shared != nil {
		p.shared.f.Close()
	}
	p.f.Close()
}

// powerLoss talla la corrent de debò i continua amb el que ha quedat al disc.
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
		s.t.Fatalf("l'escriptor parteix de la transacció %d", tx.TxID()-1)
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
	if s.rng.Intn(2) == 0 { // una part, abans del commit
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
		s.t.Fatalf("després de fallar Spill (%v), Commit dona %v", err, e)
	} else {
		err = e
	}
	dead := d.killIn == 0
	d.killIn, d.failIn = -1, -1
	switch {
	case err == nil && p.meta.TxID != txid && maps.Equal(cur, next):
		delete(s.history, txid) // s'ha alliberat tot el que s'havia creat: res a confirmar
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
		// No se sap si ha arribat a confirmar-se: cal reobrir.
		if _, err := p.BeginWrite(); !errors.Is(err, ErrFailed) {
			s.t.Fatal(err)
		}
		if err := p.Close(); err != nil {
			s.t.Fatal(err)
		}
		s.openPager(i)
	default:
		// S'ha descartat del tot, i el Pager ha de poder continuar.
		delete(s.history, txid)
	}
}

func TestPowerLoss(t *testing.T) {
	for _, shared := range []bool{false, true} {
		if shared && runtime.GOOS != "linux" {
			continue
		}
		t.Run(fmt.Sprint("shared=", shared), func(t *testing.T) {
			seeds, cuts := int64(40), 0
			if s := os.Getenv("GOISAM_STRESS"); s != "" {
				seeds = 1 << 40
			}
			limit, _ := time.ParseDuration(os.Getenv("GOISAM_STRESS"))
			start := time.Now()
			for seed := int64(0); seed < seeds && (limit == 0 || time.Since(start) < limit) && !t.Failed(); seed++ {
				t.Run(fmt.Sprint(seed), func(t *testing.T) { cuts += runPowerLoss(t, seed, shared) })
			}
			t.Logf("%d talls de corrent", cuts)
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
