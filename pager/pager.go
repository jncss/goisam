// Package pager gestiona un fitxer de pàgines de mida fixa amb semàntica
// copy-on-write (COW): les pàgines ja confirmades (committed) mai es
// modifiquen; una transacció escriu pàgines noves i, al final, canvia
// atòmicament de meta-page. Si el procés cau a mig commit, en reobrir
// s'utilitza l'última meta-page vàlida i el fitxer queda consistent.
//
// # Format del fitxer
//
//	pàgina 0, 1   meta-pages (es van alternant: txid%2)
//	pàgina >= 2   pàgines de dades (les interpreta la capa superior, el
//	              B+tree) o pàgines de la llista de lliures (les gestiona
//	              aquest paquet)
//
// Meta-page (little-endian):
//
//	 0  magic     [8]byte  "GOISAM\x00\x01"
//	 8  version   u32
//	12  pageSize  u32
//	16  txid      u64
//	24  root      u64   pàgina arrel de la capa superior (0 = buit)
//	32  freelist  u64   primera pàgina de la cadena de lliures (0 = cap)
//	40  numPages  u64   pàgines existents: [0, numPages)
//	48  free      u64   pàgines lliures, només informatiu
//	56  pending   u64   pàgines alliberades que pot veure algun lector, ídem
//	64  flPages   u64   pàgines de la llista de lliures, ídem
//	72  crc32c    u32   dels bytes [0,72)
//
// Totes les altres pàgines comencen amb PageHeader bytes reservats al pager:
//
//	0  crc32c  u32   de l'ID de la pàgina (u64) seguit dels bytes [4, pageSize)
//
// El checksum es calcula en escriure la pàgina (al Commit o a Spill) i es
// verifica cada cop que es llegeix de disc (no quan surt de la cache). Com que
// inclou l'ID, també detecta una pàgina escrita al lloc d'una altra. La capa
// superior no ha de fer servir aquests bytes: se sobreescriuen.
//
// Pàgina de la llista de lliures:
//
//	0  crc32c  u32
//	4  runs    u32
//	8  next    u64   següent pàgina de la cadena (0 = final)
//	16 trams, cadascun: txid u64, count u64, ids u64 * count
//
// txid és la transacció que va alliberar les pàgines del tram: no es poden
// reutilitzar mentre hi hagi un lector anterior. 0 vol dir que ja es pot.
//
// # Model de concurrència
//
// Un sol escriptor alhora (BeginWrite espera que l'anterior acabi, com a màxim
// Options.BusyTimeout) i molts lectors amb snapshot (BeginRead). Una pàgina alliberada per la
// transacció T només es reutilitza quan cap lector amb txid < T és viu.
//
// Amb Options.Shared, els escriptors i els lectors poden ser de processos
// diferents: vegeu shared.go.
//
// # Propietat dels buffers
//
// Els []byte que retorna Read són immutables i compartits amb la cache: no
// s'han de modificar. Els buffers de WriteTx.Alloc són modificables fins al
// Commit o a Spill; després passen a ser immutables i el cridant ja no els ha de tocar.
package pager

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// PageID identifica una pàgina. Les pàgines 0 i 1 són meta-pages i mai es
// retornen a la capa superior; l'ID 0 es fa servir com a "cap pàgina".
type PageID uint64

// unknownTxID és un txid que no té cap meta.
const unknownTxID = ^uint64(0)

const (
	MetaPages         = 2
	DefaultPageSize   = 4096
	MinPageSize       = 512
	MaxPageSize       = 65536
	DefaultCachePages = 2048
	defaultTxBytes    = 64 << 20

	// PageHeader són els bytes inicials de cada pàgina reservats al pager.
	PageHeader = 4

	version  = 3
	metaSize = 76
	flHeader = 16

	// reusable és el txid de les pàgines que no han d'esperar cap lector. Cap
	// transacció que alliberi pàgines el té. A Pager.pending hi ha la cadena de
	// lliures de la meta anterior.
	reusable = 0
)

var (
	ErrClosed      = errors.New("pager: tancat")
	ErrLocked      = errors.New("pager: fitxer obert per un altre procés")
	ErrCorrupt     = errors.New("pager: fitxer corrupte")
	ErrInvalidPage = errors.New("pager: identificador de pàgina invàlid")
	ErrDoubleFree  = errors.New("pager: pàgina alliberada dues vegades")
	ErrTxDone      = errors.New("pager: transacció ja acabada")
	ErrBusy        = errors.New("pager: temps d'espera esgotat: hi ha una altra transacció d'escriptura oberta")
	ErrFailed      = errors.New("pager: error d'E/S irrecuperable; cal tancar i reobrir")

	magic    = [8]byte{'G', 'O', 'I', 'S', 'A', 'M', 0, 1}
	crcTable = crc32.MakeTable(crc32.Castagnoli)
)

// Options configura Create i Open.
type Options struct {
	PageSize   int         // només Create; potència de 2 entre 512 i 65536 (def. 4096)
	CachePages int         // pàgines a la cache (0 = per defecte, <0 = sense cache)
	NoSync     bool        // no fer fsync (només per a tests/benchmarks: perds la durabilitat)
	FileMode   os.FileMode // només Create (def. 0600)

	// BusyTimeout és el temps màxim que BeginWrite i Close esperen l'escriptor
	// actual abans de retornar ErrBusy (<=0 = sense límit).
	BusyTimeout time.Duration

	// TxPages són les pàgines modificades que una transacció pot tenir en
	// memòria; quan en té més, Spill les escriu al fitxer (0 = les que fan 64 MB,
	// <0 = sense límit).
	TxPages int

	// Shared deixa que altres processos tinguin el fitxer obert alhora, si
	// també el demanen. Vegeu shared.go.
	Shared bool

	wrap func(disk) disk // per als tests: simula errors i talls de corrent
}

// disk és el que cal del fitxer de dades per llegir-lo i escriure'l.
type disk interface {
	io.ReaderAt
	io.WriterAt
	Truncate(size int64) error
	Sync() error
}

func (o *Options) resolve() Options {
	var r Options
	if o != nil {
		r = *o
	}
	if r.PageSize == 0 {
		r.PageSize = DefaultPageSize
	}
	switch {
	case r.CachePages == 0:
		r.CachePages = DefaultCachePages
	case r.CachePages < 0:
		r.CachePages = 0
	}
	if r.FileMode == 0 {
		r.FileMode = 0o600
	}
	return r
}

func validPageSize(ps int) bool {
	return ps >= MinPageSize && ps <= MaxPageSize && ps&(ps-1) == 0
}

// Meta és l'estat confirmat (committed) del fitxer.
type Meta struct {
	PageSize uint32
	TxID     uint64
	Root     PageID
	Freelist PageID
	NumPages PageID

	counts counts
}

func (m Meta) marshal(page []byte) {
	clear(page)
	le := binary.LittleEndian
	copy(page[0:8], magic[:])
	le.PutUint32(page[8:], version)
	le.PutUint32(page[12:], m.PageSize)
	le.PutUint64(page[16:], m.TxID)
	le.PutUint64(page[24:], uint64(m.Root))
	le.PutUint64(page[32:], uint64(m.Freelist))
	le.PutUint64(page[40:], uint64(m.NumPages))
	le.PutUint64(page[48:], uint64(m.counts.free))
	le.PutUint64(page[56:], uint64(m.counts.pending))
	le.PutUint64(page[64:], uint64(m.counts.freelist))
	le.PutUint32(page[72:], crc32.Checksum(page[:72], crcTable))
}

func parseMeta(b []byte) (Meta, error) {
	le := binary.LittleEndian
	if len(b) < metaSize {
		return Meta{}, errors.New("meta-pàgina truncada")
	}
	if !bytes.Equal(b[:8], magic[:]) {
		return Meta{}, errors.New("magic incorrecte")
	}
	if v := le.Uint32(b[8:]); v != version {
		return Meta{}, fmt.Errorf("versió %d no suportada", v)
	}
	if le.Uint32(b[72:]) != crc32.Checksum(b[:72], crcTable) {
		return Meta{}, errors.New("checksum de meta-pàgina incorrecte")
	}
	m := Meta{
		PageSize: le.Uint32(b[12:]),
		TxID:     le.Uint64(b[16:]),
		Root:     PageID(le.Uint64(b[24:])),
		Freelist: PageID(le.Uint64(b[32:])),
		NumPages: PageID(le.Uint64(b[40:])),
		counts: counts{
			free:     int(le.Uint64(b[48:])),
			pending:  int(le.Uint64(b[56:])),
			freelist: int(le.Uint64(b[64:])),
		},
	}
	switch {
	case !validPageSize(int(m.PageSize)):
		return Meta{}, fmt.Errorf("mida de pàgina invàlida: %d", m.PageSize)
	case m.NumPages < MetaPages:
		return Meta{}, errors.New("numPages invàlid")
	case m.Root >= m.NumPages || m.Freelist >= m.NumPages:
		return Meta{}, errors.New("arrel o llista de lliures fora de rang")
	}
	return m, nil
}

func readMetaAt(f io.ReaderAt, off int64) (Meta, error) {
	buf := make([]byte, metaSize)
	if _, err := f.ReadAt(buf, off); err != nil {
		return Meta{}, err
	}
	return parseMeta(buf)
}

// loadMeta tria la meta-pàgina vàlida amb el txid més alt. Si la de la
// pàgina 0 és il·legible, la mida de pàgina es busca provant la pàgina 1 a
// cada offset possible.
func loadMeta(f *os.File) (Meta, error) {
	m0, err0 := readMetaAt(f, 0)
	var m1 Meta
	err1 := errors.New("no trobada")
	if err0 == nil {
		m1, err1 = readMetaAt(f, int64(m0.PageSize))
		if err1 == nil && m1.PageSize != m0.PageSize {
			err1 = errors.New("mida de pàgina diferent")
		}
	} else {
		for ps := MinPageSize; ps <= MaxPageSize; ps <<= 1 {
			if m, err := readMetaAt(f, int64(ps)); err == nil && int(m.PageSize) == ps {
				m1, err1 = m, nil
				break
			}
		}
	}
	switch {
	case err0 == nil && err1 == nil:
		if m1.TxID > m0.TxID {
			return m1, nil
		}
		return m0, nil
	case err0 == nil:
		return m0, nil
	case err1 == nil:
		return m1, nil
	}
	return Meta{}, fmt.Errorf("%w: cap meta-pàgina vàlida (pàg. 0: %v; pàg. 1: %v)", ErrCorrupt, err0, err1)
}

func pageChecksum(id PageID, page []byte) uint32 {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(id))
	return crc32.Update(crc32.Checksum(b[:], crcTable), crcTable, page[PageHeader:])
}

func sealPage(id PageID, page []byte) {
	binary.LittleEndian.PutUint32(page, pageChecksum(id, page))
}

func pageIntact(id PageID, page []byte) bool {
	return binary.LittleEndian.Uint32(page) == pageChecksum(id, page)
}

// Pager és el fitxer de pàgines.
type Pager struct {
	f        *os.File // per als bloquejos i per tancar-lo
	d        disk     // el mateix fitxer, per a les dades
	pageSize int
	noSync   bool
	busy     time.Duration
	cache    *cache
	txPages  int     // màxim de WriteTx.dirty abans de Spill; <0 = sense límit
	shared   *shared // nil si el fitxer és només d'aquest procés

	mu      sync.Mutex // protegeix meta, counts, readers, closed, failed
	meta    Meta
	counts  counts
	readers map[uint64]int // txid -> nombre de lectors
	closed  bool
	failed  error
	writing bool // hi ha un escriptor d'aquest procés: ningú més pot fer commits

	writer   chan struct{} // capacitat 1: ple si hi ha escriptor; protegeix els camps següents
	free     []PageID
	pending  map[uint64][]PageID // alliberades per la tx T, esperant lectors < T
	flPages  []PageID            // cadena de la llista de lliures de la meta actual
	flTxID   uint64              // meta a què corresponen free, pending i flPages
	durable  uint64              // última meta que se sap del cert que és al disc
	fileSize int64
}

func newPager(f *os.File, o Options, m Meta, fileSize int64) *Pager {
	d := disk(f)
	if o.wrap != nil {
		d = o.wrap(d)
	}
	txPages := o.TxPages
	if txPages == 0 {
		txPages = defaultTxBytes / int(m.PageSize)
	}
	return &Pager{
		f:        f,
		d:        d,
		pageSize: int(m.PageSize),
		noSync:   o.NoSync,
		busy:     o.BusyTimeout,
		writer:   make(chan struct{}, 1),
		cache:    newCache(o.CachePages),
		txPages:  txPages,
		meta:     m,
		readers:  make(map[uint64]int),
		pending:  make(map[uint64][]PageID),
		fileSize: fileSize,
		flTxID:   m.TxID,
		durable:  unknownTxID,
	}
}

// publishFile és publish; els tests el canvien per provar sistemes sense enllaços.
var publishFile = publish

// Create crea un fitxer nou. Falla (os.ErrExist) si ja existeix.
//
// L'omple amb un altre nom i només li posa el definitiu quan és complet i al
// disc: si el procés mor o se'n va la llum, path no queda mai a mitges, i cap
// altre procés no l'hi pot trobar. El que pot quedar és el fitxer temporal.
func Create(path string, opts *Options) (*Pager, error) {
	o := opts.resolve()
	if !validPageSize(o.PageSize) {
		return nil, fmt.Errorf("pager: mida de pàgina invàlida: %d", o.PageSize)
	}
	if o.FileMode&0o600 != 0o600 {
		return nil, fmt.Errorf("pager: amb els permisos %v no es podria obrir", o.FileMode)
	}
	if o.Shared {
		if err := sharedSupported(); err != nil {
			return nil, err
		}
	}
	tmp := fmt.Sprintf("%s.%016x.tmp", path, rand.Uint64())
	if err := initFile(tmp, o); err != nil {
		return nil, err
	}
	err := publishFile(tmp, path)
	if err != nil {
		os.Remove(tmp)
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		// Hi ha sistemes de fitxers sense enllaços, com FAT: s'hi crea
		// directament, sense aquesta garantia.
		err = initFile(path, o)
	}
	if err != nil {
		return nil, err
	}
	if !o.NoSync {
		SyncDir(path)
	}
	return Open(path, opts) // les originals: resolve no es pot aplicar dos cops
}

// initFile crea un fitxer sense cap pàgina de dades.
func initFile(path string, o Options) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, o.FileMode)
	if err != nil {
		return err
	}
	m := Meta{PageSize: uint32(o.PageSize), NumPages: MetaPages}
	buf := make([]byte, MetaPages*o.PageSize)
	m.marshal(buf[:o.PageSize])
	m.marshal(buf[o.PageSize:])
	_, err = f.WriteAt(buf, 0)
	if err == nil && !o.NoSync {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

// Open obre un fitxer existent. La mida de pàgina es llegeix del fitxer.
func Open(path string, opts *Options) (*Pager, error) {
	o := opts.resolve()
	f, err := openFile(path)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Pager, error) {
		unlockFile(f)
		f.Close()
		return nil, err
	}
	if err := lockFile(f, o.Shared); err != nil {
		f.Close()
		return nil, err
	}
	m, err := loadMeta(f)
	for i := 0; err != nil && o.Shared && i < metaRetries; i++ {
		time.Sleep(time.Millisecond) // un altre procés l'estava escrivint
		m, err = loadMeta(f)
	}
	if err != nil {
		return fail(err)
	}
	st, err := f.Stat()
	if err != nil {
		return fail(err)
	}
	if need := int64(m.NumPages) * int64(m.PageSize); st.Size() < need {
		return fail(fmt.Errorf("%w: el fitxer fa %d bytes i en calen %d", ErrCorrupt, st.Size(), need))
	}
	p := newPager(f, o, m, st.Size())
	p.counts = m.counts
	if o.Shared {
		// La llista de lliures només es pot llegir tenint el torn d'escriptura.
		p.flTxID = unknownTxID
		if p.shared, err = openShared(path, st.Mode().Perm()); err != nil {
			return fail(err)
		}
		return p, nil
	}
	if err := p.loadFreelist(); err != nil {
		return fail(err)
	}
	p.counts = p.count()
	return p, nil
}

// lockWriter espera ser l'únic escriptor, com a màxim BusyTimeout.
func (p *Pager) lockWriter() error {
	if p.busy <= 0 {
		p.writer <- struct{}{}
		return nil
	}
	select {
	case p.writer <- struct{}{}:
		return nil
	default:
	}
	t := time.NewTimer(p.busy)
	defer t.Stop()
	select {
	case p.writer <- struct{}{}:
		return nil
	case <-t.C:
		return ErrBusy
	}
}

func (p *Pager) unlockWriter() { <-p.writer }

// SyncDir fa durable la creació o el canvi de nom de path, si el sistema ho
// permet.
func SyncDir(path string) {
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		d.Sync()
		d.Close()
	}
}

// PageSize retorna la mida de pàgina en bytes.
func (p *Pager) PageSize() int { return p.pageSize }

// FileMode retorna els permisos del fitxer.
func (p *Pager) FileMode() (os.FileMode, error) {
	st, err := p.f.Stat()
	if err != nil {
		return 0, err
	}
	return st.Mode().Perm(), nil
}

// Close tanca el fitxer. Espera que acabi l'escriptor actual; si triga més de
// BusyTimeout, retorna ErrBusy i el fitxer continua obert. Els lectors han
// d'haver acabat.
func (p *Pager) Close() error {
	if err := p.lockWriter(); err != nil {
		return err
	}
	defer p.unlockWriter()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.mu.Unlock()
	if p.shared != nil {
		p.shared.close()
	}
	unlockFile(p.f)
	return p.f.Close()
}

// Stats és una instantània de comptadors interns, útil per a tests i eines.
type Stats struct {
	PageSize      int
	TxID          uint64
	NumPages      uint64
	FreePages     int // reutilitzables ara
	PendingPages  int // alliberades però encara visibles per algun lector
	FreelistPages int // pàgines que contenen la llista de lliures
	CachePages    int
}

// counts són els comptadors de pàgines que publica cada escriptor en acabar.
type counts struct{ free, pending, freelist int }

// count els calcula. Només ho pot fer qui té el torn d'escriptura.
func (p *Pager) count() counts {
	c := counts{free: len(p.free), freelist: len(p.flPages)}
	for _, ids := range p.pending {
		c.pending += len(ids)
	}
	return c
}

// Stats no espera ningú: els comptadors són els que hi havia en acabar
// l'última transacció d'escriptura, i corresponen sempre a TxID.
func (p *Pager) Stats() Stats {
	p.mu.Lock()
	if !p.closed {
		p.refresh() // si falla, es dona l'últim estat conegut
	}
	m, c := p.meta, p.counts
	p.mu.Unlock()
	return Stats{
		PageSize:      p.pageSize,
		TxID:          m.TxID,
		NumPages:      uint64(m.NumPages),
		FreePages:     c.free,
		PendingPages:  c.pending,
		FreelistPages: c.freelist,
		CachePages:    p.cache.len(),
	}
}

func (p *Pager) readPage(id, numPages PageID) ([]byte, error) {
	if id < MetaPages || id >= numPages {
		return nil, fmt.Errorf("%w: %d", ErrInvalidPage, id)
	}
	if b, ok := p.cache.get(id); ok {
		return b, nil
	}
	buf := make([]byte, p.pageSize)
	if _, err := p.d.ReadAt(buf, int64(id)*int64(p.pageSize)); err != nil {
		return nil, fmt.Errorf("pager: llegint la pàgina %d: %w", id, err)
	}
	if !pageIntact(id, buf) {
		return nil, fmt.Errorf("%w: checksum incorrecte a la pàgina %d", ErrCorrupt, id)
	}
	p.cache.put(id, buf)
	return buf, nil
}

func (p *Pager) sync() error {
	if p.noSync {
		return nil
	}
	if err := p.d.Sync(); err != nil {
		// Després d'un fsync fallit el nucli pot haver descartat pàgines
		// brutes: continuar seria perillós.
		return p.fail(err)
	}
	return nil
}

// secureMeta assegura que la meta actual sigui al disc. Un commit reutilitza
// pàgines de l'anterior: si l'actual no hi fos i se n'anés la llum, no en
// quedaria cap de bona. Si l'ha escrit un altre procés, o un que ja ha mort, no
// se sap si en va arribar a fer l'fsync, o si li va fallar.
//
// Amb un fsync no n'hi ha prou: si l'anterior va fallar, el sistema operatiu dona
// la pàgina per neta i no la torna a escriure. Per això es reescriu igual. Les
// dades no cal, perquè la meta només s'escriu quan ja són al disc.
func (p *Pager) secureMeta(m Meta) error {
	if err := p.writeMeta(m); err != nil {
		return err
	}
	if err := p.sync(); err != nil {
		return err
	}
	p.durable = m.TxID
	return nil
}

func (p *Pager) writeMeta(m Meta) error {
	b := make([]byte, p.pageSize)
	m.marshal(b)
	if _, err := p.d.WriteAt(b, int64(m.TxID%2)*int64(p.pageSize)); err != nil {
		// Pot haver arribat sencera al disc. Si es continués des de l'anterior,
		// es reutilitzarien pàgines que aquesta fa servir.
		return p.fail(fmt.Errorf("pager: escrivint la meta-pàgina: %w", err))
	}
	return nil
}

// fail deixa el Pager inservible i retorna err.
func (p *Pager) fail(err error) error {
	p.mu.Lock()
	if p.failed == nil {
		p.failed = err
	}
	p.mu.Unlock()
	return err
}

// ---------------------------------------------------------------- lectura

// ReadTx és un snapshot de lectura: veu l'estat de l'últim commit en el
// moment de BeginRead, passi el que passi després.
type ReadTx struct {
	p    *Pager
	meta Meta
	done atomic.Bool
}

// BeginRead obre un snapshot. S'ha de tancar amb Close.
func (p *Pager) BeginRead() (*ReadTx, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, ErrClosed
	}
	if err := p.enterReader(); err != nil {
		return nil, err
	}
	m := p.meta
	p.readers[m.TxID]++
	return &ReadTx{p: p, meta: m}, nil
}

func (t *ReadTx) Meta() Meta    { return t.meta }
func (t *ReadTx) TxID() uint64  { return t.meta.TxID }
func (t *ReadTx) Root() PageID  { return t.meta.Root }
func (t *ReadTx) PageSize() int { return t.p.pageSize }

// Read retorna el contingut (immutable!) de la pàgina id.
func (t *ReadTx) Read(id PageID) ([]byte, error) {
	if t.done.Load() {
		return nil, ErrTxDone
	}
	return t.p.readPage(id, t.meta.NumPages)
}

// Close allibera el snapshot. És idempotent.
func (t *ReadTx) Close() error {
	if t.done.Swap(true) {
		return nil
	}
	p := t.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readers[t.meta.TxID]--; p.readers[t.meta.TxID] <= 0 {
		delete(p.readers, t.meta.TxID)
		return p.leaveReader()
	}
	return nil
}

// ---------------------------------------------------------------- escriptura

// WriteTx és l'única transacció d'escriptura activa.
type WriteTx struct {
	p        *Pager
	meta     Meta // estat base
	numPages PageID
	root     PageID
	dirty    map[PageID][]byte   // pàgines noves que encara es poden modificar
	spilled  map[PageID]struct{} // pàgines noves que ja són al fitxer (vegeu Spill)
	spillErr error
	freed    []PageID            // pàgines antigues alliberades (van a pending)
	freedSet map[PageID]struct{} // totes les alliberades per aquesta tx
	reusable []PageID            // pàgines d'aquesta tx alliberades abans del commit
	fromFree []PageID            // pàgines preses de la llista global (per al rollback)
	done     bool
}

// BeginWrite espera que no hi hagi cap altra transacció d'escriptura. Si passa
// BusyTimeout, retorna ErrBusy.
func (p *Pager) BeginWrite() (*WriteTx, error) {
	if err := p.lockWriter(); err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.closed || p.failed != nil {
		err := ErrClosed
		if !p.closed {
			err = fmt.Errorf("%w: %v", ErrFailed, p.failed)
		}
		p.mu.Unlock()
		p.unlockWriter()
		return nil, err
	}
	p.mu.Unlock()
	minR, err := p.enterWriter()
	if err != nil {
		p.unlockWriter()
		return nil, err
	}
	m := p.meta // amb el torn d'escriptura, no la canvia ningú més
	p.trim(m)

	// Una pàgina alliberada per la tx T només és visible per a lectors < T.
	// reusable passa sempre, hi hagi els lectors que hi hagi.
	for txid, ids := range p.pending {
		if txid <= minR {
			p.free = append(p.free, ids...)
			delete(p.pending, txid)
		}
	}
	return &WriteTx{
		p:        p,
		meta:     m,
		numPages: m.NumPages,
		root:     m.Root,
		dirty:    make(map[PageID][]byte),
		spilled:  make(map[PageID]struct{}),
		freedSet: make(map[PageID]struct{}),
	}, nil
}

// TxID és l'identificador que tindrà aquesta transacció si es confirma.
func (t *WriteTx) TxID() uint64 { return t.meta.TxID + 1 }

func (t *WriteTx) Root() PageID { return t.root }

func (t *WriteTx) PageSize() int { return t.p.pageSize }

// SetRoot canvia l'arrel que quedarà a la meta-page en fer Commit.
func (t *WriteTx) SetRoot(id PageID) error {
	if t.done {
		return ErrTxDone
	}
	if id != 0 && (id < MetaPages || id >= t.numPages) {
		return fmt.Errorf("%w: arrel %d", ErrInvalidPage, id)
	}
	t.root = id
	return nil
}

// Alloc retorna una pàgina nova (zeros) que es pot escriure fins al Commit. Els
// primers PageHeader bytes són del pager.
func (t *WriteTx) Alloc() (PageID, []byte, error) {
	if t.done {
		return 0, nil, ErrTxDone
	}
	var id PageID
	switch p := t.p; {
	case len(t.reusable) > 0:
		id = t.reusable[len(t.reusable)-1]
		t.reusable = t.reusable[:len(t.reusable)-1]
		delete(t.freedSet, id)
	case len(p.free) > 0:
		id = p.free[len(p.free)-1]
		p.free = p.free[:len(p.free)-1]
		t.fromFree = append(t.fromFree, id)
	default:
		id = t.numPages
		t.numPages++
	}
	buf := make([]byte, t.p.pageSize)
	t.dirty[id] = buf
	return id, buf, nil
}

// Free marca la pàgina com a lliure. Si és una pàgina confirmada, continua
// sent llegible pels lectors antics i no es reutilitzarà fins que aquests
// acabin.
func (t *WriteTx) Free(id PageID) error {
	if t.done {
		return ErrTxDone
	}
	if id < MetaPages || id >= t.numPages {
		return fmt.Errorf("%w: %d", ErrInvalidPage, id)
	}
	if _, dup := t.freedSet[id]; dup {
		return fmt.Errorf("%w: %d", ErrDoubleFree, id)
	}
	t.freedSet[id] = struct{}{}
	_, isDirty := t.dirty[id]
	_, isSpilled := t.spilled[id]
	if isDirty || isSpilled {
		// Només la coneix aquesta transacció: es pot reutilitzar de seguida.
		delete(t.dirty, id)
		delete(t.spilled, id)
		t.reusable = append(t.reusable, id)
	} else {
		t.freed = append(t.freed, id)
	}
	return nil
}

// Spill evita que una transacció llarga ompli la memòria: si té més
// d'Options.TxPages pàgines modificades, les escriu al fitxer. A partir de llavors
// són com les confirmades: IsDirty és fals i, per canviar-les, s'han de copiar.
// Per això només s'ha de cridar quan no hi ha cap buffer d'Alloc a mig omplir.
//
// No cal fsync ni canvia res per a ningú més: són pàgines lliures o noves, i fins
// al Commit cap meta no hi arriba. Si falla, la transacció ja no es pot confirmar.
func (t *WriteTx) Spill() error {
	if t.done {
		return ErrTxDone
	}
	if t.spillErr != nil || t.p.txPages < 0 || len(t.dirty) <= t.p.txPages {
		return t.spillErr
	}
	if t.spillErr = t.writeDirty(t.numPages); t.spillErr != nil {
		return t.spillErr
	}
	for id, b := range t.dirty {
		// Si es fa Rollback, la cache en conserva el contingut, però no es llegirà:
		// qui torni a fer servir la pàgina la demanarà abans amb Alloc.
		t.p.cache.put(id, b)
		t.spilled[id] = struct{}{}
	}
	t.dirty = make(map[PageID][]byte)
	return nil
}

// writeDirty escriu les pàgines modificades, amb el checksum. numPages són les que
// ha de tenir el fitxer.
func (t *WriteTx) writeDirty(numPages PageID) error {
	p := t.p
	ps := int64(p.pageSize)
	if p.durable != t.meta.TxID {
		if err := p.secureMeta(t.meta); err != nil {
			return err
		}
	}

	// El fitxer ha de cobrir totes les pàgines abans d'escriure.
	if need := int64(numPages) * ps; need > p.fileSize {
		if err := p.d.Truncate(need); err != nil {
			return fmt.Errorf("pager: ampliant el fitxer: %w", err)
		}
		p.fileSize = need
	}

	order := make([]PageID, 0, len(t.dirty))
	for id := range t.dirty {
		order = append(order, id)
	}
	slices.Sort(order)
	for _, id := range order {
		sealPage(id, t.dirty[id])
		if _, err := p.d.WriteAt(t.dirty[id], int64(id)*ps); err != nil {
			return fmt.Errorf("pager: escrivint la pàgina %d: %w", id, err)
		}
	}
	return nil
}

// IsDirty indica si la pàgina l'ha creat aquesta transacció i encara és en
// memòria. Només aquestes es poden modificar in-place; la resta s'han de copiar
// (COW).
func (t *WriteTx) IsDirty(id PageID) bool {
	_, ok := t.dirty[id]
	return ok
}

// Read llegeix una pàgina veient els canvis d'aquesta transacció. Si
// IsDirty(id) és cert, el buffer retornat es pot modificar.
func (t *WriteTx) Read(id PageID) ([]byte, error) {
	if t.done {
		return nil, ErrTxDone
	}
	if buf, ok := t.dirty[id]; ok {
		return buf, nil
	}
	return t.p.readPage(id, t.numPages)
}

// Rollback descarta els canvis.
func (t *WriteTx) Rollback() error {
	if t.done {
		return ErrTxDone
	}
	t.restore()
	t.finish()
	return nil
}

func (t *WriteTx) restore() {
	t.p.free = append(t.p.free, t.fromFree...)
	t.p.trim(t.meta)
}

// trim retalla el que una transacció descartada, o d'un procés que ha mort, hagi
// deixat al final del fitxer: podria haver omplert el disc. Cal el torn d'escriptura.
//
// L'última pàgina de m és la més alta de qualsevol meta, perquè NumPages no baixa mai.
// Si el Pager ha fallat no es toca res: potser hi ha una meta més nova que m.
func (p *Pager) trim(m Meta) {
	need := int64(m.NumPages) * int64(p.pageSize)
	p.mu.Lock()
	failed := p.failed != nil
	p.mu.Unlock()
	if failed || p.fileSize <= need {
		return
	}
	if p.d.Truncate(need) == nil { // si no es pot, només es perd espai
		p.fileSize = need
	}
}

func (t *WriteTx) finish() {
	t.done = true
	t.dirty, t.spilled, t.freed, t.freedSet, t.reusable, t.fromFree = nil, nil, nil, nil, nil, nil
	p := t.p
	c := p.count()
	p.mu.Lock()
	p.counts = c
	p.writing = false
	p.mu.Unlock()
	if p.shared != nil {
		unlockWrite(p.f)
	}
	p.unlockWriter()
}

// Commit fa durables els canvis: escriu les pàgines noves i la llista de
// lliures, fsync, escriu la nova meta-page i fsync. Si retorna error, la
// transacció s'ha descartat, tret que l'error sigui d'fsync o en escriure la
// meta-page: llavors no se sap si s'ha confirmat, i el Pager queda inservible
// (ErrFailed) fins que es tanqui i es reobri.
func (t *WriteTx) Commit() error {
	if t.done {
		return ErrTxDone
	}
	if len(t.dirty) == 0 && len(t.spilled) == 0 && len(t.freed) == 0 && t.spillErr == nil && t.root == t.meta.Root {
		t.restore() // res a confirmar
		t.finish()
		return nil
	}
	err := t.spillErr
	if err == nil {
		err = t.commit()
	}
	if err != nil {
		t.restore()
	}
	t.finish()
	return err
}

func (t *WriteTx) commit() error {
	p := t.p
	txid := t.meta.TxID + 1
	ps := int64(p.pageSize)

	// Estat nou (no es toca p.* fins que el commit sigui definitiu).
	newFree := make([]PageID, 0, len(p.free)+len(t.reusable))
	newFree = append(newFree, p.free...)
	newFree = append(newFree, t.reusable...)

	newPending := make(map[uint64][]PageID, len(p.pending)+1)
	for k, v := range p.pending {
		newPending[k] = v
	}
	if len(t.freed) > 0 {
		newPending[txid] = t.freed
	}
	// La cadena antiga només la necessita la meta anterior, per si aquest
	// commit queda a mitges: cap lector la llegeix, i la transacció següent ja
	// la pot reutilitzar. Si hagués d'esperar els lectors, amb un de llarg cada
	// commit deixaria pendent una cadena sencera i el fitxer creixeria
	// exponencialment.
	if len(p.flPages) > 0 {
		newPending[reusable] = p.flPages
	}
	// Pàgines per guardar la llista de lliures. Es treuen de newFree, i això
	// només pot fer que en calguin menys.
	numPages := t.numPages
	var fl []PageID
	var pages [][]freeRun
	for {
		runs := make([]freeRun, 0, len(newPending)+1)
		runs = append(runs, freeRun{reusable, newFree})
		for k, v := range newPending {
			runs = append(runs, freeRun{k, v})
		}
		if pages = p.packFreelist(runs); len(pages) <= len(fl) {
			break
		}
		for len(fl) < len(pages) {
			var id PageID
			if n := len(newFree); n > 0 {
				id = newFree[n-1]
				newFree = newFree[:n-1]
			} else {
				id = numPages
				numPages++
			}
			fl = append(fl, id)
		}
	}

	if err := t.writeDirty(numPages); err != nil {
		return err
	}
	le := binary.LittleEndian
	buf := make([]byte, p.pageSize)
	for i, id := range fl {
		clear(buf)
		if i < len(pages) {
			marshalFreelist(buf, pages[i])
		}
		if i+1 < len(fl) {
			le.PutUint64(buf[8:], uint64(fl[i+1]))
		}
		sealPage(id, buf)
		if _, err := p.d.WriteAt(buf, int64(id)*ps); err != nil {
			return fmt.Errorf("pager: escrivint la llista de lliures: %w", err)
		}
	}
	if err := p.sync(); err != nil {
		return err
	}

	// Punt de commit: la meta-page.
	m := Meta{PageSize: uint32(p.pageSize), TxID: txid, Root: t.root, NumPages: numPages}
	if len(fl) > 0 {
		m.Freelist = fl[0]
	}
	m.counts = counts{free: len(newFree), freelist: len(fl)}
	for _, v := range newPending {
		m.counts.pending += len(v)
	}
	if err := p.writeMeta(m); err != nil {
		return err
	}
	if err := p.sync(); err != nil {
		return err
	}

	// Publicació.
	p.free, p.pending, p.flPages = newFree, newPending, fl
	p.flTxID, p.durable = txid, txid
	for id, b := range t.dirty {
		p.cache.put(id, b)
	}
	p.mu.Lock()
	p.meta, p.counts = m, m.counts // alhora: Stats no els ha de veure mai barrejats
	p.mu.Unlock()
	return nil
}
