// Package goisam is an embedded storage engine: tables with a schema, a primary
// key and secondary indexes in a single file, with transactions.
//
//	type Client struct {
//		ID   int64  `goisam:"id,key,serial"`
//		Name string `goisam:"name"`
//		City string `goisam:"city,index"`
//	}
//
//	db, err := goisam.Open("data.db", nil)
//	...
//	clients, err := goisam.OpenStore[Client](db, "clients")
//	...
//	err = clients.Insert(&Client{Name: "Anna", City: "Girona"})
//
// OpenStore explains the tags. To work with tables defined at run time there
// are Tx.CreateTable, Table and Cursor.
//
// # Transactions
//
// There is only one write transaction at a time (Update waits for the previous
// one to finish) and as many read ones as needed (View). Read transactions see
// the state at the time they started, and neither block nor are blocked. While
// one is open, however, the space that is freed is not reused: it is better to
// keep them short.
//
// A Tx, its tables and its cursors are only valid within the function that
// receives them and from a single goroutine. Calling Update or Close from
// within an Update cannot work, because they would wait for themselves: they
// return ErrNeedWith.
//
// # Several processes
//
// Normally only one process can have the file open, and the others get
// ErrLocked. With Options.Shared, all those that also ask for it can have it
// open, with the same rules as within a single process: one Update at a time,
// and as many Views as needed.
package goisam

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jncss/goisam/internal/btree"
	"github.com/jncss/goisam/internal/damage"
	"github.com/jncss/goisam/internal/keyenc"
	"github.com/jncss/goisam/internal/pager"
	"github.com/jncss/goisam/internal/table"
)

// Types of the tables, for Tx.CreateTable, Tx.Table and their methods.
type (
	Def           = table.Def
	Field         = table.Field
	KeyField      = table.KeyField
	Index         = table.Index
	Table         = table.Table
	Cursor        = table.Cursor
	Prefix        = table.Prefix
	ConflictError = table.ConflictError
	Kind          = keyenc.Kind
	Stats         = pager.Stats
)

// Field types.
const (
	Int64   = keyenc.Int64
	Uint64  = keyenc.Uint64
	Float64 = keyenc.Float64
	String  = keyenc.String
	Bytes   = keyenc.Bytes
	Bool    = keyenc.Bool
)

// Errors that can be checked with errors.Is. ErrDuplicate, ErrNoRef and
// ErrInUse carry a *ConflictError, which tells the table and the fields.
var (
	ErrNotFound      = table.ErrNotFound
	ErrDuplicate     = table.ErrDuplicate
	ErrBadRow        = table.ErrBadRow
	ErrSchema        = table.ErrSchema
	ErrNoTable       = table.ErrNoTable
	ErrTableExists   = table.ErrTableExists
	ErrNoIndex       = table.ErrNoIndex
	ErrIndexExists   = table.ErrIndexExists
	ErrNoSerial      = table.ErrNoSerial
	ErrSerialFull    = table.ErrSerialFull
	ErrNoRef         = table.ErrNoRef
	ErrInUse         = table.ErrInUse
	ErrReadOnly      = table.ErrReadOnly
	ErrTxBroken      = table.ErrTxBroken
	ErrKeyType       = keyenc.ErrType
	ErrKeyTooLarge   = btree.ErrKeyTooLarge
	ErrValueTooLarge = btree.ErrValueTooLarge
	ErrLocked        = pager.ErrLocked
	ErrNoShared      = pager.ErrNoShared
	ErrClosed        = pager.ErrClosed
	ErrTxDone        = pager.ErrTxDone
	ErrFailed        = pager.ErrFailed

	// ErrBusy means that another write transaction has taken longer than
	// Options.BusyTimeout. It is worth trying again.
	ErrBusy = pager.ErrBusy

	// ErrNeedWith means that, within an Update, a Store was used that does not
	// belong to the transaction, or with that of another DB, or that Update or
	// Close were called. It must be bound to it using With. It is a mistake in the
	// program: trying again is pointless.
	ErrNeedWith = errors.New("goisam: within an Update its transaction must be used (see With)")

	// ErrInvalid means that the Validate method of the record returned an error,
	// which can also be checked with errors.Is or errors.As. See Validator.
	ErrInvalid = errors.New("goisam: invalid record")

	// ErrCorrupt means that the file is damaged, whichever layer detected it and
	// wherever it is returned, also within a transaction.
	ErrCorrupt = damage.ErrCorrupt

	// ErrVersion means that the file is not damaged, but was made by a goisam with
	// another version of the file format, which this one cannot read.
	ErrVersion = pager.ErrVersion
)

// Fold simplifies a string as indexes with the text option do: in lower case
// and without accents. It is useful for Where and OrderBy:
//
//	clients.OrderBy(goisam.Asc(func(c *Client) string { return goisam.Fold(c.Name) }))
func Fold(s string) string { return keyenc.Fold(s) }

// DefaultBusyTimeout is the default value of Options.BusyTimeout.
const DefaultBusyTimeout = 30 * time.Second

// MaxName is the maximum length, in bytes, of the name of a table, a field or an
// index. They must also be UTF-8, without the zero character.
const MaxName = table.MaxName

// Options configures Open. nil is the same as the default values.
type Options struct {
	// PageSize only applies when creating the file: a power of 2 between 512 and
	// 65536 (4096 by default). It limits the size of keys: a key, or an index entry
	// including the primary key, cannot be longer than a quarter of a page or 1024
	// bytes.
	PageSize int

	// CachePages is how many pages are kept in memory for reading (0 = as many as
	// make 32 MB, negative = none).
	CachePages int

	// TxPages is how many modified pages an Update keeps in memory: when it has
	// more, it writes them to the file as it goes, and they are not seen until it
	// is committed (0 = as many as make 64 MB, negative = no limit).
	TxPages int

	FileMode os.FileMode // permissions when creating the file (0600 by default)

	// MustExist does not create the file if it does not exist, nor the tables:
	// if one is missing, OpenStore and OpenAll return ErrNoTable and change
	// nothing. The tables that are there are adapted to their structs as always.
	// It is to be sure that a file is what is expected. A program that will need
	// new tables some day has to open the file without it to create them.
	// CreateTable and Load do create tables.
	MustExist bool

	// NoSync does not wait for the data to reach the disk. It is much faster, but
	// if the machine goes down data can be lost or the file damaged.
	NoSync bool

	// SyncEvery makes Update return without waiting for the disk, which is much
	// faster with small changes. What has been committed reaches the disk together,
	// about this long later at most (0 = each Update waits). If the program dies or
	// the power goes out, the last changes can be lost, but the file is not
	// damaged: it is as after one of the previous Updates. Sync and Close wait for
	// everything. If the disk fails meanwhile, they and the following Updates
	// return ErrFailed. It cannot be used with Shared, and it changes nothing with
	// ReadOnly or NoSync.
	SyncEvery time.Duration

	// BusyTimeout is the longest that Update and Close wait for the current Update
	// to finish before returning ErrBusy (0 = DefaultBusyTimeout, negative = no
	// limit). It should be raised if there are very long Updates.
	BusyTimeout time.Duration

	// Shared lets other processes on the same machine have the file open at the
	// same time, if they ask for it too. It creates an auxiliary file with a name
	// ending in "-readers", which must not be deleted while anybody has the
	// database open. It does not work on network drives. It is available on
	// Linux, macOS, Windows and BSD; elsewhere, Open returns ErrNoShared.
	Shared bool

	// ReadOnly opens an existing file only for reading: Update, and everything that
	// writes, returns ErrReadOnly. OpenStore and OpenAll work if the tables
	// already match the structs. Without Shared, no other process can open the
	// file meanwhile, not even to read it; with Shared, it reads alongside the
	// others, and only the "-readers" file has to be writable.
	ReadOnly bool

	// Logger receives a warning for each Update or View that takes longer than
	// SlowTx, with the line of the program that made it and where the time went:
	// waiting for the write turn, running f, and committing. It also receives an
	// error, right away, if the file cannot be written any more (ErrFailed), which
	// with SyncEvery would not be known until the next Update. With nil nothing is
	// measured. The handler must not use this database.
	Logger *slog.Logger

	// SlowTx is how long a transaction has to take for Logger to be told
	// (0 = DefaultSlowTx, negative = never).
	SlowTx time.Duration
}

// pager translates the options to those of the pager.
func (o *Options) pager() *pager.Options {
	busy := o.BusyTimeout
	if busy == 0 {
		busy = DefaultBusyTimeout
	}
	return &pager.Options{
		PageSize: o.PageSize, CachePages: o.CachePages, TxPages: o.TxPages, NoSync: o.NoSync, SyncEvery: o.SyncEvery,
		FileMode: o.FileMode, BusyTimeout: busy, Shared: o.Shared, ReadOnly: o.ReadOnly,
		OnFail: o.onFail(),
	}
}

// DB is an open file. Several goroutines can use it at once.
type DB struct {
	p         *pager.Pager
	path      string // as it was given to Open; in memory, memoryName
	readOnly  bool
	mustExist bool // the tables are not created either
	defs      table.Cache
	watch     watcher

	// updater is the goroutine that is within an Update, or 0. It is only used to
	// report right away an error that would otherwise have to be waited for or
	// would go unnoticed.
	updater atomic.Uint64
}

// Open opens the file, or creates it if it does not exist. If the file has a
// version of the format that this goisam cannot read, it returns ErrVersion and
// does not touch it.
func Open(path string, opts *Options) (*DB, error) {
	var o Options
	if opts != nil {
		o = *opts
	}
	po := o.pager()
	p, err := pager.Open(path, po)
	if errors.Is(err, os.ErrNotExist) && !o.MustExist && !o.ReadOnly {
		if p, err = pager.Create(path, po); errors.Is(err, os.ErrExist) {
			p, err = pager.Open(path, po) // somebody else has just created it
		}
	}
	if err != nil {
		if errors.Is(err, ErrCorrupt) && compressedFile(path) {
			err = fmt.Errorf("goisam: %s is a compressed backup: to open it, it has to be restored with Restore", path)
		}
		return nil, err
	}
	return &DB{p: p, path: path, readOnly: o.ReadOnly, mustExist: o.MustExist, watch: o.watcher()}, nil
}

// memoryName is the name that the backups of a database in memory start with.
const memoryName = "memory.db"

// OpenMemory creates an empty database in memory, without any file. Close loses
// all the data. It is for tests and for temporary data: everything works as with
// Open, but each call gives a different database, and all of it has to fit in
// memory.
//
//	db, err := goisam.OpenMemory(nil)
//
// To start with some data, use RestoreMemory with a backup, or DB.Load with a
// dump. CopyTo, Backup and Dump save it to a file, with the permissions of
// Options.FileMode. Shared, ReadOnly and MustExist need a file, and with them it
// returns an error. NoSync and SyncEvery change nothing.
func OpenMemory(opts *Options) (*DB, error) {
	po, err := memoryOptions(opts)
	if err != nil {
		return nil, err
	}
	p, err := pager.NewMemory(po)
	if err != nil {
		return nil, err
	}
	return &DB{p: p, path: memoryName, watch: opts.watcher()}, nil
}

// memoryOptions translates the options of a database in memory.
func memoryOptions(opts *Options) (*pager.Options, error) {
	var o Options
	if opts != nil {
		o = *opts
	}
	if o.MustExist {
		return nil, errors.New("goisam: a database in memory cannot be opened with MustExist")
	}
	return o.pager(), nil
}

// Sync waits until everything committed before is on disk. It is only needed
// with Options.SyncEvery, after a change that must not be lost; without it, each
// Update already waits. Within an Update, it does not include what that one has
// done.
func (db *DB) Sync() error { return db.p.Sync() }

// Close closes the file. It waits for the current Update to finish; if that
// takes too long it returns ErrBusy and the file stays open. Within an Update it
// returns ErrNeedWith. The Views must have finished before.
//
// With SyncEvery, it waits for what has not reached the disk yet. If that
// fails, it returns the error, but the file is closed.
func (db *DB) Close() error {
	if db.insideUpdate() {
		return fmt.Errorf("%w: Close within an Update", ErrNeedWith)
	}
	return db.p.Close()
}

// Stats returns internal counters: those of the file, as they were at the end of
// the last Update, and what has been done since it was opened, up to now.
func (db *DB) Stats() Stats { return db.p.Stats() }

// Tx is a transaction.
type Tx struct {
	tx  *table.Tx
	db  *DB
	ctx context.Context
}

// Context returns the context of the transaction: that of UpdateContext or
// ViewContext, or context.Background().
func (tx *Tx) Context() context.Context { return tx.ctx }

// Table opens a table, or returns ErrNoTable.
func (tx *Tx) Table(name string) (*Table, error) { return tx.tx.Table(name) }

// Tables returns the names of the tables, sorted.
func (tx *Tx) Tables() ([]string, error) { return tx.tx.Tables() }

// CreateTable creates an empty table.
func (tx *Tx) CreateTable(d Def) (*Table, error) { return tx.tx.CreateTable(d) }

// DropTable drops a table with all its data.
func (tx *Tx) DropTable(name string) error { return tx.tx.DropTable(name) }

// RenameTable changes the name of a table without touching its data. The ref
// of the tables that refer to it changes too. The structs have to say the new
// name: in OpenAll, with was=old the rename is done by itself.
func (tx *Tx) RenameTable(old, name string) error { return tx.tx.RenameTable(old, name) }

// Update runs f within a write transaction. If f returns nil, the changes are
// committed and, when Update returns, they are already on disk, unless
// Options.SyncEvery says otherwise. If it returns an error, or panics, they are
// all discarded.
//
// Several goroutines can call it at once. Each f runs when the one before has
// ended, and sees its changes, but they share the wait for the disk: many small
// Updates at once are much faster than one after the other. A View only sees what
// is already on disk.
//
// If what fails is the disk right at the commit, it is not known whether the
// changes were saved to it, nor those of the Updates that were waiting for the
// disk with it, which return an error too. From then on Update returns ErrFailed, and the file
// has to be closed and opened again: either all the changes or none will be
// there. With SyncEvery, those of the last Updates before it can be missing too.
func (db *DB) Update(f func(tx *Tx) error) error { return db.UpdateContext(context.Background(), f) }

// UpdateContext is Update, but it gives up when ctx ends: while it waits for the
// write turn, while the queries of f read, and right before the commit. Then it
// saves nothing and returns ctx.Err(). Once the commit has started, it goes on
// to the end. Within f, tx.Context() returns ctx.
func (db *DB) UpdateContext(ctx context.Context, f func(tx *Tx) error) (err error) {
	if db.readOnly {
		return fmt.Errorf("%w: the file is open with ReadOnly", ErrReadOnly)
	}
	me := goroutineID()
	if me != 0 && db.updater.Load() == me {
		return ErrNeedWith
	}
	var times *txTimes
	if db.watch.slow > 0 {
		times = &txTimes{start: time.Now()}
		defer func() { db.watch.report(ctx, "Update", times, err) }()
	}
	tx, err := table.BeginWriteContext(ctx, db.p, &db.defs)
	if err != nil {
		return err
	}
	if times != nil {
		times.turn = time.Now()
	}
	defer tx.Rollback() // after the Commit it does nothing
	// It is removed before letting go of the turn. The CompareAndSwap is there
	// because, after the Commit, that of another goroutine can already be in place.
	db.updater.Store(me)
	defer db.updater.CompareAndSwap(me, 0)
	err = f(&Tx{tx, db, ctx})
	if times != nil {
		times.commit = time.Now()
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	db.updater.CompareAndSwap(me, 0)
	return tx.Commit()
}

// syncTables runs f, which creates or adapts tables, in an Update; with
// ReadOnly, in a View, where it fails if it has to change anything.
func (db *DB) syncTables(f func(tx *Tx) error) error {
	if !db.readOnly {
		return db.Update(f)
	}
	err := db.View(f)
	if errors.Is(err, ErrReadOnly) {
		err = fmt.Errorf("%w: the file is open with ReadOnly, and the tables do not match the structs: %w", ErrSchema, err)
	}
	return err
}

// mustHave returns ErrNoTable, with their names, if any of the tables is missing
// and the file was opened with MustExist.
func (tx *Tx) mustHave(models ...*model) error {
	if !tx.db.mustExist {
		return nil
	}
	have, err := tx.Tables()
	if err != nil {
		return err
	}
	var missing []string
	for _, m := range models {
		if !slices.Contains(have, m.def.Name) {
			missing = append(missing, strconv.Quote(m.def.Name))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: %s (with MustExist it is not created)", ErrNoTable, strings.Join(missing, ", "))
	}
	return nil
}

// viewStore is View for a Store without a transaction. Within an Update it is
// an error: it would not see its changes. If the committed state is wanted, it
// can be asked for with View.
func (db *DB) viewStore(f func(tx *Tx) error) error {
	if db.insideUpdate() {
		return ErrNeedWith
	}
	return db.View(f)
}

// insideUpdate tells whether this goroutine is within an Update.
func (db *DB) insideUpdate() bool {
	id := db.updater.Load()
	return id != 0 && id == goroutineID()
}

// updateHere returns the number of this goroutine if it is within an Update, or
// 0. An iterator keeps it when it is made: iter.Pull walks it from another
// goroutine, where insideUpdate would notice nothing.
func (db *DB) updateHere() uint64 {
	if db.insideUpdate() {
		return db.updater.Load()
	}
	return 0
}

// stillIn tells whether the Update that updateHere returned is still open.
func (db *DB) stillIn(update uint64) bool { return update != 0 && db.updater.Load() == update }

// goroutineID returns the number of the goroutine, or 0 if it cannot find it.
// Go gives no official way to get it: it comes from the header "goroutine N
// [running]:".
func goroutineID() uint64 {
	var b [32]byte
	s, ok := bytes.CutPrefix(b[:runtime.Stack(b[:], false)], []byte("goroutine "))
	if !ok {
		return 0
	}
	var id uint64
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		id = id*10 + uint64(c-'0')
	}
	return id
}

// View runs f within a read transaction.
func (db *DB) View(f func(tx *Tx) error) error { return db.ViewContext(context.Background(), f) }

// ViewContext is View, and the queries of f stop with ctx.Err() when ctx ends.
// Within f, tx.Context() returns ctx.
func (db *DB) ViewContext(ctx context.Context, f func(tx *Tx) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if db.watch.slow > 0 {
		times := &txTimes{start: time.Now()}
		defer func() { db.watch.report(ctx, "View", times, err) }()
	}
	tx, err := table.BeginRead(db.p, &db.defs)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return f(&Tx{tx, db, ctx})
}

// Check checks the whole file: checksums, structure, that the indexes match the
// data and that no page is lost or shared. It reads all the data, but does not
// block writes. Pages that are already in the cache are not read from disk
// again.
func (db *DB) Check() error { return db.CheckContext(context.Background()) }

// CheckContext is Check, but it stops with ctx.Err() when ctx ends.
func (db *DB) CheckContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The counters are only useful if they are from the same moment as the
	// snapshot. If there are too many writes to achieve that, they are not looked
	// at.
	var tx *table.Tx
	var st Stats
	same := false
	for range 10 {
		before := db.p.Stats()
		var err error
		if tx, err = table.BeginReadContext(ctx, db.p, &db.defs); err != nil {
			return err
		}
		st = db.p.Stats()
		if same = st.TxID == before.TxID; same {
			break
		}
		tx.Rollback()
		tx = nil
	}
	if tx == nil {
		var err error
		if tx, err = table.BeginReadContext(ctx, db.p, &db.defs); err != nil {
			return err
		}
	}
	defer tx.Rollback()
	seen := make(map[pager.PageID]bool)
	shared := pager.PageID(0)
	if err := tx.Check(func(id pager.PageID) {
		if seen[id] {
			shared = id
		}
		seen[id] = true
	}); err != nil {
		return err
	}
	if shared != 0 {
		return fmt.Errorf("%w: page %d belongs to two trees", ErrCorrupt, shared)
	}
	used := pager.MetaPages + len(seen) + st.FreePages + st.PendingPages + st.FreelistPages
	if same && uint64(used) != st.NumPages {
		return fmt.Errorf("%w: there are %d pages and %d were counted", ErrCorrupt, st.NumPages, used)
	}
	return nil
}
