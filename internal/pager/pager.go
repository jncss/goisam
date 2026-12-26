// Package pager manages a file of fixed-size pages with copy-on-write (COW)
// semantics: committed pages are never modified; a transaction writes new pages
// and, at the end, switches meta pages atomically. If the process dies halfway
// through a commit, reopening the file uses the last valid meta page and the
// file is consistent.
//
// # File format
//
//	page 0, 1     meta pages (they alternate: txid%2; both can hold the same one)
//	page >= 2     data pages (interpreted by the layer above, the B+tree) or
//	              free list pages (managed by this package)
//
// Meta page (little-endian):
//
//	 0  magic     [8]byte  "GOISAM\x00\x01"
//	 8  version   u32
//	12  pageSize  u32
//	16  txid      u64
//	24  root      u64   root page of the layer above (0 = empty)
//	32  freelist  u64   first page of the free list chain (0 = none)
//	40  numPages  u64   existing pages: [0, numPages)
//	48  free      u64   free pages, informative only
//	56  pending   u64   freed pages that some reader may still see, likewise
//	64  flPages   u64   pages of the free list, likewise
//	72  crc32c    u32   of bytes [0,72)
//	76  compat    u64   features that an older program can ignore
//	84  roCompat  u64   features with which an older program can only read
//	92  incompat  u64   features without which the file cannot be read
//	100 userVer   u64   for the application; goisam keeps it and does not use it
//	108 reserved  [32]byte, zeros
//	140 crc32c    u32   of bytes [76,140)
//
// The magic, the version, the page size and the checksum must stay where they
// are in every future version: that is how a program recognises a file that is
// newer than itself (ErrVersion) and does not take it for a damaged one.
//
// Version 3 had only the bytes [0,76). Its pages are the same: a file of version
// 3 can be read with Options.ReadOld, to convert it.
//
// What a future goisam adds to the format goes, as long as it can, in a bit of
// the features, and not in a new version: a program that does not know a bit
// of incompat refuses the file (ErrVersion), one of roCompat it opens only with
// ReadOnly, and one of compat it ignores, and keeps when it writes. A feature
// can only be compat if the file is still right when a program that does not
// know it writes to it.
//
// All other pages start with PageHeader bytes and end with PageTrailer bytes
// reserved for the pager:
//
//	0           crc32c  u32   of the page ID (u64) followed by bytes [4, pageSize)
//	4           kind    u8    what the page is; the pager does not look at it
//	...
//	pageSize-8  txid    u64   transaction that wrote the page
//
// The checksum is computed when the page is written (at Commit or Spill) and
// verified every time it is read from disk (not when it comes from the cache).
// As it includes the ID, it also detects a page written in the place of
// another. The txid must not be later than the snapshot that reads the page:
// otherwise it is a page reused by a later transaction, which no meta that the
// snapshot reaches can point to. The layer above only sees the page without
// the trailer, and must not use the first PageHeader bytes: they are
// overwritten. It writes the kind: 1 to 3 are those of the B+tree, and
// KindFreelist is that of the pager.
//
// Version 3 had no trailer: the layer above sees all the page.
//
// Free list page:
//
//	0   crc32c  u32
//	4   kind    u8    KindFreelist
//	8   next    u64   next page of the chain (0 = end)
//	16  chunks  u32
//	24  chunks, each: txid u64, size u32, and size bytes of spans
//
// The spans are pairs of uvarints: the gap from the end of the previous span of
// the chunk (from 0 in the first one), and the number of consecutive pages.
// txid is the transaction that freed them: they cannot be reused while there is
// an earlier reader. 0 means that they already can.
//
// # Concurrency model
//
// One writer at a time (BeginWrite waits for the previous one to finish, for at
// most Options.BusyTimeout) and many snapshot readers (BeginRead). A page freed
// by transaction T is only reused when no reader with txid < T is alive.
//
// With Options.Shared, the writers and the readers can be in different
// processes: see shared.go.
//
// # Buffer ownership
//
// The []byte values returned by Read are immutable and shared with the cache:
// they must not be modified. The buffers of WriteTx.Alloc can be modified until
// Commit or Spill; after that they are immutable and the caller must not touch
// them any more.
package pager

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jncss/goisam/internal/damage"
)

// PageID identifies a page. Pages 0 and 1 are meta pages and are never returned
// to the layer above; ID 0 is used as "no page".
type PageID uint64

// unknownTxID is a txid that no meta has.
const unknownTxID = ^uint64(0)

const (
	MetaPages         = 2
	DefaultPageSize   = 4096
	MinPageSize       = 512
	MaxPageSize       = 65536
	defaultCacheBytes = 32 << 20
	defaultTxBytes    = 64 << 20

	// PageHeader is the number of bytes at the start of each page reserved for the
	// pager.
	PageHeader = 4

	// KindFreelist is the kind (byte 4) of the free list pages. The layer above
	// must use others.
	KindFreelist = 4

	// PageTrailer is the number of bytes at the end of each page reserved for the
	// pager. The layer above does not see them.
	PageTrailer = 8

	version    = 4
	oldVersion = 3 // the one that ReadOld reads
	metaSize   = 144
	oldMeta    = 76 // the size of a meta page of oldVersion
	flHeader   = 24

	// reusable is the txid of the pages that do not have to wait for any reader. No
	// transaction that frees pages has it. In Pager.pending it holds the free list
	// chain of the previous meta.
	reusable = 0
)

var (
	ErrClosed      = errors.New("goisam: closed")
	ErrLocked      = errors.New("goisam: file open by another process")
	ErrCorrupt     = damage.ErrCorrupt
	ErrVersion     = errors.New("goisam: the file has another version of the format")
	ErrInvalidPage = errors.New("goisam: invalid page identifier")
	ErrDoubleFree  = errors.New("goisam: page freed twice")
	ErrTxDone      = errors.New("goisam: transaction already finished")
	ErrBusy        = errors.New("goisam: timed out waiting: another write transaction is open")
	ErrFailed      = errors.New("goisam: unrecoverable I/O error; close and reopen the file")
	ErrReadOnly    = errors.New("goisam: opened read-only")

	magic    = [8]byte{'G', 'O', 'I', 'S', 'A', 'M', 0, 1}
	crcTable = crc32.MakeTable(crc32.Castagnoli)
)

// Options configures Create and Open.
type Options struct {
	PageSize   int         // only for Create; a power of 2 between 512 and 65536 (default 4096)
	CachePages int         // pages in the cache (0 = as many as fit in 32 MB, <0 = no cache)
	NoSync     bool        // do not fsync (only for tests and benchmarks: durability is lost)
	FileMode   os.FileMode // only for Create (default 0600)

	// SyncEvery makes Commit return without waiting for the disk: a flush, at most
	// this long later, makes all the commits durable together (0 = each Commit
	// waits). It does not go with Shared. See relaxed.go.
	SyncEvery time.Duration

	// BusyTimeout is the maximum time that BeginWrite and Close wait for the
	// current writer before returning ErrBusy (<=0 = no limit).
	BusyTimeout time.Duration

	// TxPages is how many modified pages a transaction can keep in memory; when it
	// has more, Spill writes them to the file (0 = as many as fit in 64 MB, <0 = no
	// limit).
	TxPages int

	// Shared lets other processes have the file open at the same time, if they ask
	// for it too. See shared.go.
	Shared bool

	// ReadOnly opens the file only for reading: BeginWrite returns ErrReadOnly.
	// Without Shared the file is still locked for this Open alone, because a
	// reader that is not registered would not stop a writer from reusing its
	// pages.
	ReadOnly bool

	// ReadOld, with ReadOnly and without Shared, also opens the files of the
	// previous version of the format, to convert them.
	ReadOld bool

	// OnFail is called once, with the error, when the Pager becomes unusable. The
	// write turn may be held, so it must not use the Pager.
	OnFail func(error)

	wrap func(disk) disk // for the tests: it simulates errors and power cuts
}

// disk is what is needed from the data file to read and write it.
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
	if r.FileMode == 0 {
		r.FileMode = 0o600
	}
	return r
}

// check checks the options for creating a file.
func (o Options) check() error {
	if !validPageSize(o.PageSize) {
		return fmt.Errorf("goisam: invalid page size: %d", o.PageSize)
	}
	if o.FileMode&0o600 != 0o600 {
		return fmt.Errorf("goisam: with permissions %v it could not be opened", o.FileMode)
	}
	return nil
}

func validPageSize(ps int) bool {
	return ps >= MinPageSize && ps <= MaxPageSize && ps&(ps-1) == 0
}

// Meta is the committed state of the file.
type Meta struct {
	PageSize uint32
	TxID     uint64
	Root     PageID
	Freelist PageID
	NumPages PageID

	counts   counts
	features Features
	userVer  uint64
	format   uint32 // version of the format it was read with
}

// Features are the bits of the meta page that say what the file uses beyond the
// format of its version. See the comment of the package.
type Features struct{ Compat, ROCompat, Incompat uint64 }

// The features that this goisam knows: none yet.
var known Features

// unknown returns the bits of f that this goisam does not know.
func (f Features) unknown() Features {
	return Features{f.Compat &^ known.Compat, f.ROCompat &^ known.ROCompat, f.Incompat &^ known.Incompat}
}

// writable returns ErrVersion if this goisam can read the file but not write to
// it.
func (m Meta) writable() error {
	if u := m.features.unknown(); u.ROCompat != 0 {
		return &versionError{m.format, fmt.Sprintf("the file uses features of a newer goisam (%#x): it can only be opened with ReadOnly", u.ROCompat)}
	}
	return nil
}

// fits returns ErrCorrupt if a file of size bytes lacks pages of m.
func (m Meta) fits(size int64) error {
	if need := int64(m.NumPages) * int64(m.PageSize); size < need {
		return fmt.Errorf("%w: the file is %d bytes long and needs %d", ErrCorrupt, size, need)
	}
	return nil
}

// versionError is ErrVersion, saying why.
type versionError struct {
	v   uint32 // the version of the file
	why string
}

func (e *versionError) Error() string        { return ErrVersion.Error() + ": " + e.why }
func (e *versionError) Is(target error) bool { return target == ErrVersion }

// IsOld tells whether err is the ErrVersion of a file of the format that
// Options.ReadOld reads, which can be converted.
func IsOld(err error) bool {
	var v *versionError
	return errors.As(err, &v) && v.v == oldVersion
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
	le.PutUint64(page[76:], m.features.Compat)
	le.PutUint64(page[84:], m.features.ROCompat)
	le.PutUint64(page[92:], m.features.Incompat)
	le.PutUint64(page[100:], m.userVer)
	le.PutUint32(page[140:], crc32.Checksum(page[76:140], crcTable))
}

// parseMeta returns ErrVersion, with only the PageSize, if the page is intact but
// of another version of the format. If it is of oldVersion, the error says so
// (IsOld), and the Meta is complete.
func parseMeta(b []byte) (Meta, error) {
	le := binary.LittleEndian
	if len(b) < oldMeta {
		return Meta{}, errors.New("truncated meta page")
	}
	if !bytes.Equal(b[:8], magic[:]) {
		return Meta{}, errors.New("wrong magic")
	}
	v := le.Uint32(b[8:])
	if le.Uint32(b[72:]) != crc32.Checksum(b[:72], crcTable) {
		return Meta{}, fmt.Errorf("wrong meta page checksum, version %d", v)
	}
	if v != version && v != oldVersion {
		advice := "it needs a newer goisam"
		if v < oldVersion {
			advice = "export it with goisam dump from the program that made it"
		}
		return Meta{PageSize: le.Uint32(b[12:])}, &versionError{v, fmt.Sprintf("%d, and this program reads %d: %s", v, version, advice)}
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
		format: v,
	}
	if v == version {
		if len(b) < metaSize {
			return Meta{}, errors.New("truncated meta page")
		}
		if le.Uint32(b[140:]) != crc32.Checksum(b[76:140], crcTable) {
			return Meta{}, errors.New("wrong checksum of the features of the meta page")
		}
		m.features = Features{le.Uint64(b[76:]), le.Uint64(b[84:]), le.Uint64(b[92:])}
		m.userVer = le.Uint64(b[100:])
	}
	switch {
	case !validPageSize(int(m.PageSize)):
		return Meta{}, fmt.Errorf("invalid page size: %d", m.PageSize)
	case m.NumPages < MetaPages:
		return Meta{}, errors.New("invalid numPages")
	case m.Root >= m.NumPages || m.Freelist >= m.NumPages:
		return Meta{}, errors.New("root or free list out of range")
	}
	if v == oldVersion {
		return m, &versionError{v, fmt.Sprintf("%d, and this program reads %d: convert it with goisam upgrade, or Upgrade", v, version)}
	}
	if u := m.features.unknown(); u.Incompat != 0 {
		return Meta{PageSize: m.PageSize}, &versionError{v, fmt.Sprintf("the file uses features of a newer goisam (%#x)", u.Incompat)}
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

// loadMeta picks the valid meta page with the highest txid. If the one in page
// 0 is unreadable, the page size is found by trying page 1 at every possible
// offset. If either is of another version, it returns ErrVersion even if the
// other one is good: that one would be an old state.
//
// With allowOld, a file of oldVersion is read as if it were of this one.
func loadMeta(f io.ReaderAt, allowOld bool) (Meta, error) {
	readMetaAt := func(f io.ReaderAt, off int64) (Meta, error) {
		m, err := readMetaAt(f, off)
		if allowOld && IsOld(err) {
			err = nil
		}
		return m, err
	}
	m0, err0 := readMetaAt(f, 0)
	if errors.Is(err0, ErrVersion) {
		return Meta{}, err0
	}
	var m1 Meta
	err1 := errors.New("not found")
	if err0 == nil {
		m1, err1 = readMetaAt(f, int64(m0.PageSize))
		if err1 == nil && m1.PageSize != m0.PageSize {
			err1 = errors.New("different page size")
		}
	} else {
		for ps := MinPageSize; ps <= MaxPageSize; ps <<= 1 {
			if m, err := readMetaAt(f, int64(ps)); (err == nil || errors.Is(err, ErrVersion)) && int(m.PageSize) == ps {
				m1, err1 = m, err
				break
			}
		}
	}
	if errors.Is(err1, ErrVersion) {
		return Meta{}, err1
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
	return Meta{}, fmt.Errorf("%w: no valid meta page (page 0: %v; page 1: %v)", ErrCorrupt, err0, err1)
}

func pageChecksum(id PageID, page []byte) uint32 {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(id))
	return crc32.Update(crc32.Checksum(b[:], crcTable), crcTable, page[PageHeader:])
}

// sealPage puts the txid and the checksum in a whole page.
func sealPage(id PageID, page []byte, txid uint64) {
	binary.LittleEndian.PutUint64(page[len(page)-PageTrailer:], txid)
	binary.LittleEndian.PutUint32(page, pageChecksum(id, page))
}

func pageTxID(page []byte) uint64 {
	return binary.LittleEndian.Uint64(page[len(page)-PageTrailer:])
}

func pageIntact(id PageID, page []byte) bool {
	return binary.LittleEndian.Uint32(page) == pageChecksum(id, page)
}

// Pager is the file of pages.
type Pager struct {
	f        *os.File    // for the locks and for closing it; nil in memory
	d        disk        // the same file, for the data
	mem      *memDisk    // d, if it is in memory
	mode     os.FileMode // that of a copy, in memory
	readOnly bool
	old      bool // a file of oldVersion: the pages have no trailer
	pageSize int
	noSync   bool
	busy     time.Duration
	cache    *cache
	txPages  int      // maximum of WriteTx.dirty before Spill; <0 = no limit
	shared   *shared  // nil if the file belongs to this process only
	relaxed  *relaxed // nil if each commit goes to the disk on its own: see relaxed.go

	mu      sync.Mutex // protects meta, counts, synced, readers, closed, failed, durable
	meta    Meta
	counts  counts
	synced  Meta           // with group commit, the last durable one, with its counts: see visible
	readers map[uint64]int // txid -> number of readers
	oldest  *ReadTx        // open readers of this process, from the oldest one
	newest  *ReadTx
	act     activity
	closed  bool
	failed  error
	writing bool   // there is a writer in this process: nobody else can commit
	durable uint64 // last meta known for certain to be on disk

	writer   chan struct{} // capacity 1: full if there is a writer; protects the fields below
	free     spans
	pending  map[uint64]spans // freed by tx T, waiting for readers < T
	flPages  []PageID         // free list chain of the current meta
	flTxID   uint64           // meta that free, pending and flPages correspond to
	fileSize int64

	onFail func(error)
	epoch  time.Time // the times are kept as what has gone by since then: it is cheaper than time.Now
}

// activity is the part of Stats that counts what has been done since Open.
type activity struct {
	reads, writes, busy, syncs uint64
	openReads                  int
	turnWait, syncTime         time.Duration
}

func newPager(f *os.File, d disk, o Options, m Meta, fileSize int64) *Pager {
	if o.wrap != nil {
		d = o.wrap(d)
	}
	// They are counted in pages, but what matters is the memory they take.
	cachePages := max(o.CachePages, 0)
	if o.CachePages == 0 {
		cachePages = defaultCacheBytes / int(m.PageSize)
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
		readOnly: o.ReadOnly,
		old:      m.format == oldVersion,
		busy:     o.BusyTimeout,
		writer:   make(chan struct{}, 1),
		cache:    newCache(cachePages),
		txPages:  txPages,
		meta:     m,
		readers:  make(map[uint64]int),
		pending:  make(map[uint64]spans),
		fileSize: fileSize,
		flTxID:   m.TxID,
		durable:  unknownTxID,
		onFail:   o.OnFail,
		epoch:    time.Now(),
	}
}

// publishFile is publish; the tests replace it to try systems without links.
var publishFile = publish

// Publish gives the finished file tmp the name path, and fails (os.ErrExist) if
// path already exists: unlike os.Rename, it never replaces a file that another
// program has just created there. On file systems without links, like FAT, it
// checks that path does not exist and renames, without that guarantee. If it
// fails, tmp is still there.
func Publish(tmp, path string) error {
	err := publishFile(tmp, path)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	if _, e := os.Lstat(path); e == nil {
		return &os.LinkError{Op: "rename", Old: tmp, New: path, Err: os.ErrExist}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	return os.Rename(tmp, path)
}

// Create creates a new file. It fails (os.ErrExist) if it already exists.
//
// It fills it under another name and only gives it the final one when it is
// complete and on disk: if the process dies or the power goes out, path is
// never left half done, and no other process can find it in that state. What
// may be left is the temporary file.
func Create(path string, opts *Options) (*Pager, error) {
	o := opts.resolve()
	if err := o.check(); err != nil {
		return nil, err
	}
	if o.Shared {
		if o.SyncEvery > 0 {
			return nil, errRelaxedShared
		}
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
		// Some file systems have no links, like FAT: there the file is created
		// directly, without this guarantee.
		err = initFile(path, o)
	}
	if err != nil {
		return nil, err
	}
	if !o.NoSync {
		SyncDir(path)
	}
	return Open(path, opts) // the original ones: resolve cannot be applied twice
}

// firstMeta returns the meta of a file without any data page, and its content.
func firstMeta(o Options) (Meta, []byte) {
	m := Meta{PageSize: uint32(o.PageSize), NumPages: MetaPages, format: version}
	buf := make([]byte, MetaPages*o.PageSize)
	m.marshal(buf[:o.PageSize])
	m.marshal(buf[o.PageSize:])
	return m, buf
}

// initFile creates a file without any data page.
func initFile(path string, o Options) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, o.FileMode)
	if err != nil {
		return err
	}
	_, buf := firstMeta(o)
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

// Open opens an existing file. The page size is read from the file.
func Open(path string, opts *Options) (*Pager, error) {
	o := opts.resolve()
	if o.Shared && o.SyncEvery > 0 {
		return nil, errRelaxedShared
	}
	flag := os.O_RDWR
	if o.ReadOnly {
		flag = os.O_RDONLY
	}
	f, err := openFile(path, flag)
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
	old := o.ReadOld && o.ReadOnly && !o.Shared
	m, err := loadMeta(f, old)
	for i := 0; err != nil && o.Shared && i < metaRetries; i++ {
		time.Sleep(time.Millisecond) // another process was writing it
		m, err = loadMeta(f, false)
	}
	if err != nil {
		return fail(err)
	}
	if err := m.writable(); err != nil && !o.ReadOnly {
		return fail(err)
	}
	st, err := f.Stat()
	if err != nil {
		return fail(err)
	}
	if err := m.fits(st.Size()); err != nil {
		return fail(err)
	}
	p := newPager(f, f, o, m, st.Size())
	p.counts = m.counts
	if o.Shared {
		// The free list can only be read while holding the write turn.
		p.flTxID = unknownTxID
		if p.shared, err = openShared(path, st.Mode().Perm(), f); err != nil {
			return fail(err)
		}
		return p, nil
	}
	if err := p.start(); err != nil {
		return fail(err)
	}
	if p.relaxed = newRelaxed(o, p); p.relaxed != nil {
		p.counts = p.count() // relaxed has the chain
	}
	p.synced = m
	p.synced.counts = p.counts
	return p, nil
}

// start reads the free list of a file that belongs to this Pager alone.
func (p *Pager) start() error {
	if p.old {
		// Its free list is of another format, and nothing reads it: it is only
		// read to be converted.
		return nil
	}
	if err := p.loadFreelist(); err != nil {
		return err
	}
	p.counts = p.count()
	return nil
}

// lockWriter waits to be the only writer, for at most BusyTimeout.
func (p *Pager) lockWriter() error { return p.lockWriterContext(context.Background()) }

// lockWriterContext is lockWriter, and it also gives up when ctx ends.
func (p *Pager) lockWriterContext(ctx context.Context) error {
	select {
	case p.writer <- struct{}{}:
		return nil
	default:
	}
	var timeout <-chan time.Time
	if p.busy > 0 {
		t := time.NewTimer(p.busy)
		defer t.Stop()
		timeout = t.C
	}
	select {
	case p.writer <- struct{}{}:
		return nil
	case <-timeout:
		return ErrBusy
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Pager) unlockWriter() { <-p.writer }

// SyncDir makes the creation or renaming of path durable, if the system allows
// it.
func SyncDir(path string) {
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		d.Sync()
		d.Close()
	}
}

// PageSize returns the page size in bytes.
func (p *Pager) PageSize() int { return p.pageSize }

// FileMode returns the permissions of the file; in memory, those of the options.
func (p *Pager) FileMode() (os.FileMode, error) {
	if p.mem != nil {
		return p.mode, nil
	}
	st, err := p.f.Stat()
	if err != nil {
		return 0, err
	}
	return st.Mode().Perm(), nil
}

// Close closes the file. It waits for the current writer to finish; if that
// takes longer than BusyTimeout, it returns ErrBusy and the file stays open.
// The readers must have finished.
//
// With SyncEvery it makes durable what is not yet. If it cannot, it returns the
// error, but the file is closed all the same.
func (p *Pager) Close() error {
	if err := p.lockWriter(); err != nil {
		return err
	}
	defer p.unlockWriter()
	unsynced := p.Sync()
	if p.relaxed != nil && p.relaxed.group {
		unsynced = nil // each Commit tells its own
	}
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
	if p.mem != nil {
		p.mem.free()
		p.cache.clear()
		return nil
	}
	unlockFile(p.f)
	return errors.Join(unsynced, p.f.Close())
}

// Stats is a snapshot of internal counters, useful for tests and tools.
type Stats struct {
	Format        int // version of the file format
	PageSize      int
	TxID          uint64
	NumPages      uint64
	FreePages     int // reusable now
	PendingPages  int // freed but still visible to some reader
	FreelistPages int // pages that hold the free list
	CachePages    int

	// What this process has done since it opened the file. Those of the other
	// processes, with Shared, are not counted.
	Reads      uint64        // read transactions begun, also those of Check, Backup...
	Writes     uint64        // write transactions that have got their turn
	Busy       uint64        // those that have not, and have given ErrBusy
	TurnWait   time.Duration // what all of them have waited for it
	Syncs      uint64        // times that the disk has been waited for (fsync)
	SyncTime   time.Duration // how long it has taken, in all
	OpenReads  int           // read transactions open now
	OldestRead time.Duration // how long the oldest of them has been open: the space freed meanwhile is not reused
}

// counts are the page counters that each writer publishes when it finishes.
type counts struct{ free, pending, freelist int }

// count computes them. Only the holder of the write turn can do it.
func (p *Pager) count() counts {
	c := counts{free: p.free.count(), freelist: len(p.flPages)}
	for _, s := range p.pending {
		c.pending += s.count()
	}
	if p.relaxed != nil {
		p.relaxed.count(&c)
	}
	return c
}

// visible returns the state that a new reader sees. p.mu must be held.
func (p *Pager) visible() (Meta, counts) {
	if p.relaxed != nil && p.relaxed.group {
		return p.synced, p.synced.counts
	}
	return p.meta, p.counts
}

// Stats waits for nobody: the counters of pages are those at the end of the last
// write transaction, and they always correspond to TxID. Those of what has been
// done since Open are of this moment.
func (p *Pager) Stats() Stats {
	p.mu.Lock()
	if !p.closed {
		p.refresh() // if it fails, the last known state is given
	}
	m, c := p.visible()
	a := p.act
	var oldest time.Duration
	if p.oldest != nil {
		oldest = time.Since(p.epoch) - p.oldest.begun
	}
	p.mu.Unlock()
	return Stats{
		Reads: a.reads, Writes: a.writes, Busy: a.busy, TurnWait: a.turnWait,
		Syncs: a.syncs, SyncTime: a.syncTime, OpenReads: a.openReads, OldestRead: oldest,

		Format:        int(m.format),
		PageSize:      p.pageSize,
		TxID:          m.TxID,
		NumPages:      uint64(m.NumPages),
		FreePages:     c.free,
		PendingPages:  c.pending,
		FreelistPages: c.freelist,
		CachePages:    p.cache.len(),
	}
}

// readPage reads a page of a snapshot with numPages pages and transaction txid,
// and returns it without the trailer.
func (p *Pager) readPage(id, numPages PageID, txid uint64) ([]byte, error) {
	if id < MetaPages || id >= numPages {
		return nil, fmt.Errorf("%w: %d", ErrInvalidPage, id)
	}
	buf, ok := p.cache.get(id)
	if !ok {
		buf = make([]byte, p.pageSize)
		if _, err := p.d.ReadAt(buf, int64(id)*int64(p.pageSize)); err != nil {
			return nil, fmt.Errorf("goisam: reading page %d: %w", id, err)
		}
		if !pageIntact(id, buf) {
			return nil, fmt.Errorf("%w: wrong checksum in page %d", ErrCorrupt, id)
		}
		p.cache.put(id, buf)
	}
	if p.old {
		return buf, nil
	}
	if w := pageTxID(buf); w == 0 || w > txid {
		return nil, fmt.Errorf("%w: page %d was written by transaction %d, and it is read from %d", ErrCorrupt, id, w, txid)
	}
	return buf[:len(buf)-PageTrailer], nil
}

func (p *Pager) sync() error {
	if p.noSync {
		return nil
	}
	start := time.Since(p.epoch)
	err := p.d.Sync()
	took := time.Since(p.epoch) - start
	p.mu.Lock()
	p.act.syncs++
	p.act.syncTime += took
	p.mu.Unlock()
	if err != nil {
		// After a failed fsync the kernel may have dropped dirty pages: going on would
		// be dangerous.
		return p.fail(err)
	}
	return nil
}

// secureMeta makes sure that the current meta is on disk. A commit reuses pages
// of the previous one: if the current one were not there and the power went
// out, no good one would be left. If it was written by another process, or by
// one that has died, it is not known whether it got to call fsync, or whether
// that failed.
//
// An fsync is not enough: if the previous one failed, the operating system
// considers the page clean and does not write it again. That is why it is
// rewritten anyway. The data does not need it, because the meta is only written
// when the data is already on disk.
//
// If the other meta page has no valid meta, it may have pieces of a commit
// m.TxID+1 that a power cut left halfway. The next commit has the same txid and
// writes there: if it were cut too, its pieces and the old ones could make up a
// meta with a good checksum that is of neither, and that points to pages of
// both. A copy of m wipes them out first.
func (p *Pager) secureMeta(m Meta) error {
	if err := p.writeMeta(m); err != nil {
		return err
	}
	other := 1 - m.TxID%2
	if o, err := readMetaAt(p.d, int64(other)*int64(p.pageSize)); err != nil || o.TxID > m.TxID {
		if err := p.writeMetaAt(m, other); err != nil {
			return err
		}
	}
	if err := p.sync(); err != nil {
		return err
	}
	p.mu.Lock()
	p.durable = m.TxID
	p.mu.Unlock()
	return nil
}

func (p *Pager) writeMeta(m Meta) error { return p.writeMetaAt(m, m.TxID%2) }

// writeMetaAt writes m in meta page slot, which is normally m.TxID%2.
func (p *Pager) writeMetaAt(m Meta, slot uint64) error {
	b := make([]byte, p.pageSize)
	m.marshal(b)
	if _, err := p.d.WriteAt(b, int64(slot)*int64(p.pageSize)); err != nil {
		// It may have reached the disk whole. Going on from the previous one would
		// reuse pages that this one needs.
		return p.fail(fmt.Errorf("goisam: writing the meta page: %w", err))
	}
	return nil
}

// fail makes the Pager unusable and returns err.
func (p *Pager) fail(err error) error {
	p.mu.Lock()
	first := p.failed == nil
	if first {
		p.failed = err
	}
	p.mu.Unlock()
	if first && p.onFail != nil {
		p.onFail(err)
	}
	return err
}

// ---------------------------------------------------------------- reading

// ReadTx is a read snapshot: it sees the state of the last commit at the time
// of BeginRead, whatever happens later.
type ReadTx struct {
	p    *Pager
	meta Meta
	done atomic.Bool

	begun      time.Duration // since Pager.epoch
	prev, next *ReadTx       // the open readers before and after this one
}

// BeginRead opens a snapshot. It must be closed with Close.
func (p *Pager) BeginRead() (*ReadTx, error) {
	begun := time.Since(p.epoch) // without p.mu, which all the readers want
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, ErrClosed
	}
	if err := p.enterReader(); err != nil {
		return nil, err
	}
	m, _ := p.visible()
	p.readers[m.TxID]++
	t := &ReadTx{p: p, meta: m, begun: begun, prev: p.newest}
	if t.prev != nil {
		t.prev.next = t
	} else {
		p.oldest = t
	}
	p.newest = t
	p.act.reads++
	p.act.openReads++
	return t, nil
}

func (t *ReadTx) Meta() Meta    { return t.meta }
func (t *ReadTx) TxID() uint64  { return t.meta.TxID }
func (t *ReadTx) Root() PageID  { return t.meta.Root }
func (t *ReadTx) PageSize() int { return t.p.pageSize }

// Read returns the content (immutable!) of page id.
func (t *ReadTx) Read(id PageID) ([]byte, error) {
	if t.done.Load() {
		return nil, ErrTxDone
	}
	return t.p.readPage(id, t.meta.NumPages, t.meta.TxID)
}

// Close releases the snapshot. It is idempotent.
func (t *ReadTx) Close() error {
	if t.done.Swap(true) {
		return nil
	}
	p := t.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if t.prev != nil {
		t.prev.next = t.next
	} else {
		p.oldest = t.next
	}
	if t.next != nil {
		t.next.prev = t.prev
	} else {
		p.newest = t.prev
	}
	t.prev, t.next = nil, nil // whoever keeps t does not keep the others
	p.act.openReads--
	if p.readers[t.meta.TxID]--; p.readers[t.meta.TxID] <= 0 {
		delete(p.readers, t.meta.TxID)
		return p.leaveReader()
	}
	return nil
}

// ---------------------------------------------------------------- writing

// WriteTx is the only active write transaction.
type WriteTx struct {
	p        *Pager
	meta     Meta // base state
	numPages PageID
	root     PageID
	dirty    map[PageID][]byte   // new pages that can still be modified
	spilled  map[PageID]struct{} // new pages that are already in the file (see Spill)
	spillErr error
	freed    []PageID            // old pages that have been freed (they go to pending)
	freedSet map[PageID]struct{} // all the ones freed by this tx
	reusable []PageID            // pages of this tx freed before the commit
	fromFree []PageID            // pages taken from the global list (for the rollback)
	done     bool
}

// BeginWrite waits until there is no other write transaction. After
// BusyTimeout, it returns ErrBusy.
func (p *Pager) BeginWrite() (*WriteTx, error) { return p.BeginWriteContext(context.Background()) }

// BeginWriteContext is BeginWrite, but it stops waiting for the turn, and
// returns ctx.Err(), when ctx ends.
func (p *Pager) BeginWriteContext(ctx context.Context) (*WriteTx, error) {
	if p.readOnly {
		return nil, ErrReadOnly
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start := time.Since(p.epoch)
	if err := p.lockWriterContext(ctx); err != nil {
		p.waited(start, err)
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
	minR, err := p.enterWriter(ctx)
	p.waited(start, err)
	if err != nil {
		p.unlockWriter()
		return nil, err
	}
	p.mu.Lock()
	m := p.meta // with the write turn, only a flush changes it, and just the TxID
	p.mu.Unlock()
	p.trim(m)
	if p.relaxed != nil {
		p.relaxed.release(p)
	}

	// A page freed by tx T is only visible to readers < T. reusable always passes,
	// whatever readers there are.
	for txid, ids := range p.pending {
		if txid <= minR {
			p.free, _ = union(p.free, ids)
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

// waited counts a wait for the write turn, from start. If err is not nil, it has
// not been got.
func (p *Pager) waited(start time.Duration, err error) {
	took := time.Since(p.epoch) - start
	p.mu.Lock()
	defer p.mu.Unlock()
	p.act.turnWait += took
	switch {
	case err == nil:
		p.act.writes++
	case errors.Is(err, ErrBusy):
		p.act.busy++
	}
}

// TxID is the identifier that this transaction will have if it is committed.
// With SyncEvery, it will be the next one if there is a flush meanwhile.
func (t *WriteTx) TxID() uint64 { return t.meta.TxID + 1 }

func (t *WriteTx) Root() PageID { return t.root }

func (t *WriteTx) PageSize() int { return t.p.pageSize }

// SetRoot changes the root that Commit will leave in the meta page.
func (t *WriteTx) SetRoot(id PageID) error {
	if t.done {
		return ErrTxDone
	}
	if id != 0 && (id < MetaPages || id >= t.numPages) {
		return fmt.Errorf("%w: root %d", ErrInvalidPage, id)
	}
	t.root = id
	return nil
}

// Alloc returns a new page (zeroed) that can be written until Commit. The first
// PageHeader bytes belong to the pager, and so does the end of the page, which
// the buffer leaves out.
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
		id = p.free.pop()
		t.fromFree = append(t.fromFree, id)
	default:
		id = t.numPages
		t.numPages++
	}
	buf := make([]byte, t.p.pageSize)
	t.dirty[id] = buf
	return id, buf[:len(buf)-PageTrailer], nil
}

// Free marks the page as free. If it is a committed page, old readers can still
// read it, and it will not be reused until they finish.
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
		// Only this transaction knows about it: it can be reused right away.
		delete(t.dirty, id)
		delete(t.spilled, id)
		t.reusable = append(t.reusable, id)
	} else {
		t.freed = append(t.freed, id)
	}
	return nil
}

// Spill keeps a long transaction from filling the memory: if it has more than
// Options.TxPages modified pages, it writes them to the file. From then on they
// are like committed ones: IsDirty is false and they must be copied to be
// changed. That is why it must only be called when no Alloc buffer is half
// filled.
//
// It needs no fsync and changes nothing for anybody else: they are free or new
// pages, and no meta reaches them until Commit. If it fails, the transaction
// can no longer be committed.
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
		// After a Rollback the cache still has the content, but it will not be read:
		// whoever uses the page again will ask for it first with Alloc.
		t.p.cache.put(id, b)
		t.spilled[id] = struct{}{}
	}
	t.dirty = make(map[PageID][]byte)
	return nil
}

// writeDirty writes the modified pages, with their checksum. numPages is how
// many pages the file must have.
func (t *WriteTx) writeDirty(numPages PageID) error {
	p := t.p
	ps := int64(p.pageSize)
	// With SyncEvery, once one is durable its pages are no longer reused.
	if d := p.durableTxID(); d != t.meta.TxID && (p.relaxed == nil || d == unknownTxID) {
		if err := p.secureMeta(t.meta); err != nil {
			return err
		}
	}

	// The file must cover all the pages before writing.
	if need := int64(numPages) * ps; need > p.fileSize {
		if err := p.d.Truncate(need); err != nil {
			return fmt.Errorf("goisam: growing the file: %w", err)
		}
		p.fileSize = need
	}

	order := make([]PageID, 0, len(t.dirty))
	for id := range t.dirty {
		order = append(order, id)
	}
	slices.Sort(order)
	for _, id := range order {
		sealPage(id, t.dirty[id], t.TxID())
		if _, err := p.d.WriteAt(t.dirty[id], int64(id)*ps); err != nil {
			return fmt.Errorf("goisam: writing page %d: %w", id, err)
		}
	}
	return nil
}

// IsDirty tells whether the page was created by this transaction and is still
// in memory. Only those can be modified in place; the rest must be copied
// (COW).
func (t *WriteTx) IsDirty(id PageID) bool {
	_, ok := t.dirty[id]
	return ok
}

// Read reads a page including the changes of this transaction. If IsDirty(id)
// is true, the returned buffer can be modified.
func (t *WriteTx) Read(id PageID) ([]byte, error) {
	if t.done {
		return nil, ErrTxDone
	}
	if buf, ok := t.dirty[id]; ok {
		return buf[:len(buf)-PageTrailer], nil
	}
	return t.p.readPage(id, t.numPages, t.TxID())
}

// Rollback discards the changes.
func (t *WriteTx) Rollback() error {
	if t.done {
		return ErrTxDone
	}
	t.restore()
	t.finish()
	t.p.settle(t.meta.TxID) // see relaxed.go; an error stays in p.failed
	return nil
}

func (t *WriteTx) restore() {
	t.p.free, _ = union(t.p.free, spansOf(t.fromFree))
	t.p.trim(t.meta)
}

// trim cuts off what a discarded transaction, or one from a dead process, has
// left at the end of the file: it could have filled the disk. It needs the
// write turn.
//
// The last page of m is the highest of any meta, because NumPages never goes
// down. If the Pager has failed nothing is touched: there may be a meta newer
// than m.
func (p *Pager) trim(m Meta) {
	need := int64(m.NumPages) * int64(p.pageSize)
	p.mu.Lock()
	failed := p.failed != nil
	p.mu.Unlock()
	if failed || p.fileSize <= need {
		return
	}
	if p.d.Truncate(need) == nil { // if it cannot be done, only space is lost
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
		p.shared.unlockWrite()
	}
	p.unlockWriter()
}

// writeFreelist writes the free list in the pages fl. There can be more than
// needed.
func (p *Pager) writeFreelist(fl []PageID, pages []flPage, txid uint64) error {
	buf := make([]byte, p.pageSize)
	for i, id := range fl {
		clear(buf)
		var pg flPage
		if i < len(pages) {
			pg = pages[i]
		}
		var next PageID
		if i+1 < len(fl) {
			next = fl[i+1]
		}
		marshalFreelist(buf, pg, next)
		sealPage(id, buf, txid)
		if _, err := p.d.WriteAt(buf, int64(id)*int64(p.pageSize)); err != nil {
			return fmt.Errorf("goisam: writing the free list: %w", err)
		}
	}
	return nil
}

// Commit makes the changes durable: it writes the new pages and the free list,
// calls fsync, writes the new meta page and calls fsync again. If it returns an
// error, the transaction has been discarded, unless the error is from fsync or
// from writing the meta page: then it is not known whether it was committed,
// and the Pager is unusable (ErrFailed) until it is closed and reopened.
//
// Those that are committed at the same time from several goroutines share both
// fsyncs. With Options.SyncEvery they are left for later. See relaxed.go.
func (t *WriteTx) Commit() error {
	txid, err := t.enter()
	if err == ErrTxDone {
		return err
	}
	// Also if it has failed or had nothing to do: it may have seen changes that are
	// not on disk yet.
	if e := t.p.settle(txid); err == nil {
		err = e
	}
	if r := t.p.relaxed; err == nil && r != nil && !r.group && r.full() {
		err = t.p.Sync()
	}
	return err
}

// enter does the part of Commit that needs the write turn, and lets it go. It
// returns the transaction that has to be durable for Commit to end.
func (t *WriteTx) enter() (txid uint64, err error) {
	if t.done {
		return 0, ErrTxDone
	}
	if len(t.dirty) == 0 && len(t.spilled) == 0 && len(t.freed) == 0 && t.spillErr == nil && t.root == t.meta.Root {
		t.restore() // nothing to commit
		t.finish()
		return t.meta.TxID, nil
	}
	err = t.spillErr
	if err == nil {
		err = t.commit()
	}
	txid = t.meta.TxID
	if err == nil {
		txid++
	} else {
		t.restore()
	}
	t.finish()
	return txid, err
}

func (t *WriteTx) commit() error {
	p := t.p
	r := p.relaxed
	if r != nil {
		r.commit.Lock()
		defer r.commit.Unlock()
		p.mu.Lock()
		t.meta.TxID = p.meta.TxID // a flush may have changed it
		p.mu.Unlock()
	}
	txid := t.meta.TxID + 1

	// New state (p.* is not touched until the commit is final).
	newFree, _ := union(p.free, spansOf(t.reusable)) // a copy: p.free does not change

	newPending := make(map[uint64]spans, len(p.pending)+1)
	for k, v := range p.pending {
		newPending[k] = v
	}
	freed := t.freed
	var held []PageID
	if r != nil {
		freed, held = r.split(freed)
	}
	if len(freed) > 0 {
		k := txid
		if r != nil && r.group {
			k = reusable // no reader can see them: see relaxed.go
		}
		newPending[k] = spansOf(freed)
	}
	// The old chain is only needed by the previous meta, in case this commit is
	// left halfway: no reader reads it, and the next transaction can already reuse
	// it. If it had to wait for the readers, with a long one each commit would
	// leave a whole chain pending and the file would grow exponentially.
	if len(p.flPages) > 0 && r == nil {
		newPending[reusable] = spansOf(p.flPages)
	}
	numPages := t.numPages
	take := func() PageID {
		if len(newFree) > 0 {
			return newFree.pop()
		}
		numPages++
		return numPages - 1
	}
	// Pages to store the free list. They are taken from newFree, which can only
	// make fewer of them necessary.
	var fl, reserve []PageID
	var pages []flPage
	var base freeState
	if r == nil {
		order := slices.Sorted(maps.Keys(newPending))
		for {
			runs := make([]freeRun, 0, len(newPending)+1)
			runs = append(runs, freeRun{reusable, newFree})
			for _, k := range order {
				runs = append(runs, freeRun{k, newPending[k]})
			}
			if pages = p.packFreelist(runs); len(pages) <= len(fl) {
				break
			}
			for len(fl) < len(pages) {
				fl = append(fl, take())
			}
		}
	} else {
		base = freeState{free: newFree, pending: newPending, waiting: r.waiting}
		for n := r.missing(p, base, len(r.held)+len(held), numPages); n > 0; n-- {
			reserve = append(reserve, take())
		}
		// p.free and p.pending will be changed by the next writer.
		base.free, base.pending = slices.Clone(newFree), maps.Clone(newPending)
	}

	if err := t.writeDirty(numPages); err != nil {
		return err
	}
	if err := p.writeFreelist(fl, pages, txid); err != nil {
		return err
	}
	// Empty: if the disk is full, it has to be known now that this commit can still
	// be discarded, and not in the flush.
	if err := p.writeFreelist(reserve, nil, txid); err != nil {
		return err
	}
	if r == nil {
		if err := p.sync(); err != nil {
			return err
		}
	}

	// Commit point: the meta page.
	m := Meta{PageSize: uint32(p.pageSize), TxID: txid, Root: t.root, NumPages: numPages,
		features: t.meta.features, userVer: t.meta.userVer, format: version}
	if len(fl) > 0 {
		m.Freelist = fl[0]
	}
	m.counts = counts{free: newFree.count(), freelist: len(fl)}
	for _, v := range newPending {
		m.counts.pending += v.count()
	}
	if r == nil {
		if err := p.writeMeta(m); err != nil {
			return err
		}
		if err := p.sync(); err != nil {
			return err
		}
	}

	// Publication.
	p.free, p.pending, p.flPages = newFree, newPending, fl
	p.flTxID = txid
	if r != nil {
		r.committed(p, t, base, held, reserve)
		r.countLocked(&m.counts)
	}
	for id, b := range t.dirty {
		p.cache.put(id, b)
	}
	p.mu.Lock()
	p.meta, p.counts = m, m.counts // at once: Stats must never see them mixed
	if r == nil {
		p.durable = txid
	}
	p.mu.Unlock()
	return nil
}
