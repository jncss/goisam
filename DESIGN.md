# goisam design

An embedded database for Go: tables with indexes and transactions in a single file. This
document is for whoever modifies its code: the decisions made, what each layer expects from
the others and how it is tested. To use it, see the [guide](docs/en/README.md); the file
format, byte by byte, is in [its page 11](docs/en/11-file-format.md), which must be updated if it changes.

Module: `github.com/jncss/goisam`.

## Goals

- An **embedded** engine (like bbolt / SQLite). By default the file belongs to a single process
  (`flock`, `pager.ErrLocked`); with `Options.Shared`, to several on the same machine.
- **A single file** with data and indexes in the same page space.
- **Variable-size records**, with an optional schema of typed fields.
- An API with **explicit cursors**, without any hidden “current record” state.
- **Very easy to program**: the main interface is Go structs with tags (`OpenStore`).

## Design decisions

| Topic | Decision |
|---|---|
| Structure | **Clustered** B+tree: the record lives in the primary B+tree. Secondary indexes point to the primary key. |
| Writing | **Copy-on-write**: new pages are written and the meta page is switched. No WAL. |
| Concurrency | **One writer** + many readers with a **snapshot** (simple MVCC, LMDB/bbolt style). No record locks. |
| Disk access | `ReadAt/WriteAt` with its own LRU cache. **No** mmap for now (it can be added as an optimization). |
| Leaf pages | *Slotted page* (slot table at the start, records from the end) with compaction. |
| Large records | **Overflow** with a **fixed** threshold (not configurable per table): if key + value > `MaxInline` = page/4 + 32, the leaf holds key + total length + pointer to a chain of pages. Value limit: 16 MB. |
| Integrity | CRC32C of each page (it includes the ID), computed when writing it and verified when reading it from disk, not from the cache. |
| Keys | Limited to `keyenc.MaxKeySize` = 1024 bytes. Duplicates: the primary key is appended as an implicit suffix so that each entry is unique. |
| Record format | Fixed fields first, then the variable ones with a table of offsets. **Schema version in the header** of each record for schema evolution. The record also includes the fields of the primary key. |
| `NULL` | Allowed in `Nullable` fields. It sorts before any value (after, with `Desc`). It cannot be in the primary key, and does not count as a duplicate in a unique index. |
| `Serial` | Auto-increment `Int64` field, one per table and defined when creating it. `nil` asks for the next value; a larger explicit value moves the counter forward; deleted ones are not reused; a failed insertion or a rollback uses up no numbers. |
| References | A field with `Ref` (tag `ref=table`): the value is the (single-field) primary key of a record of another table or of the same one, or NULL. With `Cascade` (`ref=table:cascade`), deleting that record also deletes this one; otherwise, `ErrInUse`. No deferred check when inserting. A key that begins with the field is needed. |
| Schema evolution | Adding or removing a field rewrites no record. The definition keeps all the fields there have been, with the versions in which they are valid. |
| Name | `goisam` (package and module, lower case, no hyphen). |

## Current state

- [x] `keyenc/`: key encoding that sorts with `bytes.Compare` (int64, uint64, float64, string, bytes, bool; descending; composite keys; partial keys as prefixes; `PrefixEnd`).
- [x] `pager/`: file of pages, 2 alternating meta pages (`txid%2`) with CRC32C, persistent free list with checksum, `ReadTx`/`WriteTx` transactions, LRU cache, `flock`.
- [x] `btree/`: COW B+tree on top of `WriteTx`/`ReadTx` (slotted pages, `Get/Put/Delete`, splits, merges, cursor with `First/Last/Seek/SeekLT/Next/Prev`, `Check` of invariants).
- [x] Overflow for large values ([btree/overflow.go](internal/btree/overflow.go)), up to 16 MB (`MaxValue`).
- [x] CRC32C checksum in every page (file format version 3).
- [x] `record/`: record encoding with `NULL` (bitmap) and direct access to each field.
- [x] `table/`: catalog, tables, secondary indexes (unique or not) in the same transaction, schema evolution (`AddField`/`DropField`/`RenameField`/`RenameTable`), cursors by index and `Tx.Check` of the whole file.
- [x] Mode shared between processes ([pager/shared.go](internal/pager/shared.go)), tested by killing processes at random.
- [x] `Serial` (auto-increment) fields, with the counter in the catalog.
- [x] Public API in the root package ([goisam.go](goisam.go)): `Open`, `Update`, `View`, `Check`, `Stats`. Example in [example_test.go](example_test.go).
- [x] The [cmd/goisam](cmd/goisam/main.go) tool: `show [options] file [table [condition...]]`, `check file`, `dump file [table]` (JSON lines), `load file [input]`, `compact file new`, `backup file folder [n]` and `restore backup new`.
- [x] Structs with tags: `OpenStore[T]`, `Store` and `Query` ([store.go](store.go), [model.go](model.go)), and all the tables together with `OpenAll[T]` and `Tables[T]` ([tables.go](tables.go)). The user guide is in [docs/](docs/en/README.md), and the README is only its cover page.
- [x] Example program: [examples/shop](examples/shop/README.md), a web with tests. If the API changes, it must still be the recommended way of doing things.

## Contract of the pager (the B+tree must respect it)

- Pages **0 and 1 are meta pages**; ID 0 means “no page”. They are never returned to the layer above.
- COW pattern: `Alloc()` → write → `SetRoot(new)` → `Free(old)` → `Commit()`.
- The page cache is divided into up to 16 shards, each with its lock and its own LRU ([pager/cache.go](internal/pager/cache.go)): with a single lock, 8 goroutines only read twice as fast as one.
- `ReadTx.Read` returns an **immutable** `[]byte` shared with the cache: do not modify it.
- The buffers of `WriteTx.Alloc` can be modified until `Commit` or `Spill`; after that they are immutable.
- `WriteTx.Spill` writes the modified pages to the file if there are more than `Options.TxPages` (64 MB), so that a large transaction does not fill the memory. From then on they are treated like committed ones (`IsDirty` is false: they are copied), but when freed they are reused right away. The B+tree calls it at the start of `Put` and `Delete`, and **only there**: in the middle of a modification there are half-written buffers. Before writing, the same guarantee as at the commit is needed (`durable`). If it fails, the transaction cannot be committed.
- When a transaction is discarded (and when one begins, in case a process had died), `trim` cuts the file back to `NumPages`: otherwise, an `Update` that fills the disk would leave it full. It is never done if the pager is in `ErrFailed`, because there may be a newer meta on disk.
- Only a page with `WriteTx.IsDirty(id)` can be modified in place; the rest must be copied.
- A page freed by transaction T is only reused when no reader with txid < T is alive. Exception: the chain of the old free list (key `reusable` of `pending`), which no reader reads, is reused in the next transaction; if it waited for the readers, the file would grow exponentially.
- The free list is kept as `spans` (ranges of consecutive pages), in memory and in the file, where each range is two uvarints. Each commit rewrites it whole, but the pages that a big delete frees are usually consecutive: after a `Clear` of 500,000 pages it is a page, and not the 4 MB of one `u64` per page that format 3 wrote. The cost is proportional to the number of ranges, not of pages. `union` always makes a copy: `commit` must not touch `p.free` until the meta is written.
- With a `WriteTx` open, `BeginWrite()` and `Close()` wait for at most `BusyTimeout` and then give `ErrBusy` (in the pager, 0 = no limit). `Stats()` never waits: it gives the counters published by the last writer, consistent with `TxID`.
- **Group commit** (all in the comment of [relaxed.go](internal/pager/relaxed.go)): `Commit` writes its pages, lets the next writer in, and waits for a flush that it shares with those that have committed meanwhile (`settle`). It is the same machinery as `SyncEvery`, and what changes is who sees what. `p.meta` is the last commit, from which the next writer goes on; `p.synced`, the last durable one, is what readers and `Stats` see (`visible`). A transaction does not end, not even with `Rollback` or with nothing to save, until what it has seen is durable: otherwise it could tell somebody about data that a power cut undoes. What `f` itself does before the end of its `Update` is not covered. `Shared` and `NoSync` commit on their own, with the old code.
- The oldest reader of a writer (`enterWriter`) is never newer than `p.synced`, even if there are no readers: one can begin right then, and `release` would hand over its pages if a flush ended in between. `TestGroupReaderDuringBegin` does exactly that.
- A commit writes its new reserve pages, empty, so that a full disk shows up there, where it can be discarded, and not in the flush, which leaves the pager in `ErrFailed`.
- `TestPowerLossGroup` and `TestPowerLossRelaxed` are the same simulator. In the first one, no cut can undo what a reader has seen or what a `Commit` has returned.
- If an `fsync` or the writing of the meta page fails, it is not known whether the commit was saved: the pager is left in `ErrFailed` and has to be closed and reopened. Other write errors discard the transaction and it is possible to go on.
- Before reusing anything, `writeDirty` (commit and `Spill`) must know that the current meta is on disk (`durable`); otherwise, `secureMeta` **rewrites** it and calls `fsync`. The `fsync` alone is not enough: after a failed one, Linux considers the page clean.
- `Create` fills a temporary file and puts it in place (`publish`) without ever overwriting anything: with a link, or on Windows with `MoveFileEx`, because there no name of a file that somebody has open can be deleted. Only without links (FAT, outside Windows) it creates it directly. It may leave a `.tmp` if the process dies.
- All access to the data goes through `p.d` (the `disk` interface), not `p.f`: that way the simulator in [pager/crash_test.go](internal/pager/crash_test.go) can intercept it.
- `NewMemory` ([pager/memory.go](internal/pager/memory.go), `goisam.OpenMemory`) is a `Pager` whose `disk` is a `memDisk`, and without `f`: whatever uses `p.f` must look at `p.mem` first. The rest is the same code, with its checksums, its two meta pages and its cache, so that a test in memory tests the same as one on disk. `ReadMemory` fills it with a whole file, for `RestoreMemory`: one of format 3 can only be read, and is copied to another in memory.
- The **first 4 bytes** of each page (`PageHeader`) belong to the pager: it puts the checksum there when writing the page. The layer above must not use them.
- A page with a wrong checksum gives `pager.ErrCorrupt` when read.
- On Windows, `Open` retries for three seconds if there is a “sharing violation” (`openFile`): that is what whoever opens the file right when `publish` is renaming it gets.
- File locking: `flock`, or `LockFileEx` on Windows ([pager/lock_windows.go](internal/pager/lock_windows.go)) on a single byte far beyond the data, because there locks prevent reading. On other systems (`lock_other.go`) there is none.

## Shared mode (`Options.Shared`)

The design is in the comment of [pager/shared.go](internal/pager/shared.go). What must not be broken:

- The state in memory (`meta`, `free`, `pending`, `flPages`, cache) can be old. `refresh` brings the meta up to date and empties the cache; `free`/`pending`/`flPages` are only valid while holding the write turn and if `flTxID == meta.TxID`.
- Each run of the free list carries the txid that freed it: another process has to know what it can reuse.
- Every page except the meta ones ends with the txid that wrote it (`PageTrailer`), set by `sealPage`. `readPage` refuses a page newer than the snapshot that reads it (`ErrCorrupt`): it would be one reused after a meta that points to it, or written in the wrong place. The layers above get the buffer without the trailer and take every size from its length, so that the pages of format 3, which have none, are read the same way. Byte 4 is the kind of every page: 1 to 3 of the B+tree, `KindFreelist` (4) of the pager.
- Reading the meta and registering (reader), and looking at who is registered (writer), are done with the readers table locked. Without that, a writer could recycle pages of a reader that is just starting.
- Every process must use the same readers file. The path is resolved (`EvalSymlinks`) before adding `-readers`, and `markOpen` finds out whether others have the data file open: on Linux and Windows with a shared lock of `openLock` in the data file; on macOS and BSD, where `flock` and `fcntl` locks are the same and `F_GETLK` would see every `flock`, by trying to make its own `flock` exclusive for a moment (two that open the file at the very same moment through different readers files could both believe they are alone). Whoever finds others, but nobody alive in its readers file, gets `ErrLocked` (`checkOthers`). Without that, a file renamed while open, or a deleted readers file, would let a writer reuse the pages of readers it cannot see. A hard link is not detected.
- The write turn has a queue (`queueLock`): without it, a process that never stops writing leaves the others waiting for seconds.
- The locks belong to each `Open`, not to each process: two `Open`s of the same process are good for testing it. Each system gets there in its own way (`locks_*.go`, explained in shared.go): OFD locks on Linux, `LockFileEx` on Windows, and on macOS and BSD POSIX locks with a record of the process, because closing any descriptor of the file would lose them all. The tag `goisam_posix` makes Linux use the POSIX ones, and the CI tests them that way too. Long test: `GOISAM_STRESS=60s go test -run SharedProcesses .` (also with `-tags goisam_posix`).
- `cmd/goisam` opens in shared mode if the `-readers` file is there, and with `ReadOnly` for everything except `drop`, `clear` and `rename`.

## Read-only and cancelling

- `Options.ReadOnly` opens the data file with `O_RDONLY`; `pager.BeginWrite` returns `ErrReadOnly`, and `DB.Update` too, before that. Without `Shared` the lock is still exclusive: a reader that is not registered would not stop a writer from reusing its pages, and a shared lock would let a `Shared` writer in. `OpenStore` and `OpenAll` synchronize in a `View` (`DB.syncTables`): if anything has to change, the table layer gives `ErrReadOnly`.
- `UpdateContext` waits for the turn with `ctx` (`lockWriterContext`, and in shared mode `poll`), and looks at `ctx` again right before `Commit`. The queries look at it every `checkEvery` (256) entries in `Query.each`, which every read goes through: `Query.WithContext`, or else that of the `Tx` of `With`. The commit itself is never interrupted. `CheckContext`, `CopyToContext`, `BackupContext`, `RestoreContext` and `UpgradeContext` look at it each time a page is read (`table.BeginReadContext`) or a block of a file (`ctxReader`), and once more before publishing the file: from there on they finish. `TestStopAnywhere` stops them at each of those places.
- `Table.Clear` drops the trees, which stay usable and empty. It does not need the closure of `DeleteAll`: if another table has any non-NULL value in a field that refers to it (`referred`, which reads at most two entries of its index), it returns `ErrInUse`, also with `Cascade`.

## Contract of the B+tree (the layers above must respect it)

- `btree.View(tx, root)` to read, `btree.Edit(tx, root)` to modify. The `Tree` **does not store its root**: after modifying, `Root()` has to be saved (with `SetRoot` or in a catalog).
- Unique keys. Limits: key `MaxKey` = min(1024, page/4), value `MaxValue` = 16 MB. With pages smaller than 4096 the maximum key is therefore smaller than `keyenc.MaxKeySize`.
- If `Put`/`Delete` fails with an error that is not about sizes, a `Rollback` is needed; if it failed halfway, the `Tree` refuses to go on.
- In an `Edit` tree, what `Get` and `Cursor.Value` return is only valid until the next modification. With `View` they are immutable.
- The tree can be modified while it is being walked with a cursor: `Next`/`Prev` go on from the last key.
- A range `[lo, hi)` is walked forward with `Seek(lo)` and backwards with `SeekLT(hi)` (or `Last` if `PrefixEnd` returned nil).
- Nodes that are not very full (< 1/4) are only merged if they fit together with a sibling; otherwise they are left like that on purpose.
- A page with an impossible structure gives `btree.ErrCorrupt`, never a panic.
- In a `View` tree, a cursor does not read again the pages that a search shares with its previous position (`Tree.find`). `table.Cursor.Row` takes advantage of it to look up the records of an index.
- `Cursor.Value()` returns `([]byte, error)` and reads the overflow at that moment, on each call: walking only keys does not load the large values.
- Overflow chains are immutable: changing a large value rewrites all of it.

## Contract of the tables (the public API must respect it)

- The root of the file is the **catalog**: table name -> definition in JSON, with the roots of the trees. `Commit` saves there the roots that have changed.
- The definitions are kept parsed between transactions ([table/cache.go](internal/table/cache.go)): parsing the JSON was 60% of a separate `Get`. They are only used if the catalog holds exactly the same bytes, so nothing ever has to be invalidated. A `schema` is shared by several goroutines: it is **never modified**, another one is created (`newSchema`, `Table.save`). What belongs to a transaction (trees, `Serial` counter) is in `Table`.
- A record is a **positional** `[]any`, in the order of the definition; `DropField` shifts the positions of the fields after it.
- Index entry = indexed fields + primary key, with an empty value. The whole of it must fit in `btree.MaxKey`.
- Foreseeable errors (duplicates, types, sizes, schema) are detected **before** modifying anything and the transaction is still valid. If a modification fails halfway, the `Tx` returns `ErrTxBroken` and `Commit` refuses.
- References ([table/ref.go](internal/table/ref.go)): they are only stored by the table that has the field. Who refers to whom comes from walking the catalog, once per transaction and only if something is deleted (`Tx.refs`, about 0.1 ms with 20 tables with references); every schema change must clear it. `DeleteAll` (and `Delete`, which uses it) first computes everything that must go (`closure`, in memory: only the keys) and then deletes it; the requested records can refer to each other in a circle; a reference without `Cascade` is only an error if the record that has it does not go too by some other path.
- `ErrDuplicate`, `ErrNoRef` and `ErrInUse` are always returned inside a `*ConflictError` ([table/conflict.go](internal/table/conflict.go)), which tells the table, the fields and the values.
- `Default` only applies to the records from before `AddField`; in `Insert` all the values must be given.
- `Update` cannot change the primary key: `Delete` + `Insert` is needed.
- A `Tx` belongs to a single goroutine; to read in parallel, one `BeginRead` in each.
- `AddIndex` sorts the entries in batches of `fillBatch` bytes before inserting them: in primary key order, each one would touch a different page.
- If the fields of an index are modified while it is being walked, a record can show up again.

## Contract of `Store`

- Tags: `goisam:"name,option[=index][:position][:desc][:text]"`; an unknown option is an error (to detect typos).
- The struct rules over the indexes (it creates, rebuilds and drops them), but **never drops fields**: those it does not know are kept in `Update`/`Upsert`, and in `Insert` they are left NULL or with the zero value. Indexes on unknown fields are not touched either.
- `was=name` (`model.rename`) renames the field before comparing anything, since keys are compared by name. If the table already has the current name it does nothing, even if the old one is there too: an older program may have created it again. Then the old field keeps its data but loses its indexes and its `ref` (`model.previous`): this struct always leaves it with the zero value, and a unique one would not let it insert. The index with the same name as the field is renamed, not rebuilt.
- `Options.SyncEvery` ([relaxed.go](internal/pager/relaxed.go)): commits without fsync, and a flush that makes them durable together. Writing the meta without waiting for the pages would not do: the power could go out with only the meta on disk. So the meta is not written either, and the pages of the last durable one are not reused until the next one is. The format is the same. `TestPowerLossRelaxed` is its power cut simulator, with commits and transactions half done during the fsync; any change there must go through it with `GOISAM_STRESS`.
- With `Options.MustExist`, `Tx.mustHave` gives `ErrNoTable`, with the names of all the missing tables, before `OpenStore` or `OpenAll` synchronize any. `OpenAll` looks after the renames of `was`. `CreateTable` and `Load` do create tables, because there it has been asked for.
- `was=old` in the tag of a table of `OpenAll` calls `Tx.RenameTable` before synchronizing anything, and only if the table with the current name does not exist. `RenameTable` moves the entry of the catalog and rewrites the `Ref` of the tables that point to it, in the same transaction; the trees are not touched.
- References are synchronized separately (`syncRefs`), once all the tables and indexes are there. As with indexes, the struct rules over them, except for the fields it does not know.
- Fields are matched by name with `Table.Columns()` on each operation, because the schema can change while the `Store` is open.
- `time.Time` is stored as an `Int64` in **microseconds** (in nanoseconds the zero value would not fit) and read in UTC. `Field.Time` marks those fields in the catalog, only as information for the tool and other programs: no layer below reads it. `syncTable` sets it (or clears it) in the tables that already exist, but not with `ReadOnly`: a file without the marks is not one that does not match. `Load` does not take it for a different definition either.
- A serial set to zero means “assign one” in `Insert`/`Upsert`, and “keep the one there is” if it is outside the key and the record already exists.
- `Validate() error` (`Validator`) is called in `Store.write`, for all the records and before opening the transaction, and in `change` (`Modify` and `Query.Update`), before looking at whether the key has changed. The error carries `ErrInvalid`. The layers below know nothing about it.
- `Query` is immutable: each method returns a copy (beware of sharing `where`). First the limits of the index are applied, then `Where`, `OrderBy` (stable) and finally `Limit`; `Reverse` reverses the whole result, ties included. With `OrderBy`, `All` has already closed its transaction when it gives the first record.
- `Query.AfterRecord` uses the whole index entry (fields + primary key), which is unique: that is why it neither repeats nor skips. Without `OrderBy`, `each` goes straight there, unless the lower limit is further on; with it, `scan` filters (`follows`) and breaks ties with the order of the walk. The record given is first put as it would be read (`model.stored`), because the table does not keep the nanoseconds. [page_test.go](page_test.go) compares random paged queries with whole ones.
- `Query.Explain` ([explain.go](explain.go)) runs the query for real and counts in `scan` the records it reads; there is no planner, so there is nothing to predict.
- `Query.Update`/`Delete` read all the records before touching any (otherwise, changing a field of the index being walked would repeat some). `Update` checks that the primary key does not change: otherwise, it would overwrite another record.
- `Sum`, `Summarize`, `GroupBy` and `CountBy` ([group.go](group.go)) are functions and not methods because a Go method cannot have new types. They walk `Query.All`: they must respect everything the query says.
- `Join` and `JoinMany` ([join.go](join.go)) are also functions over `Query.All`. They take the relation from the `ref` of the struct, which guarantees an index on that side and a key of a single field on the other. Both tables are bound to the same transaction, which stays open during the whole walk, also with `OrderBy`. If only one has `With`, the other follows it. They keep no cache of the records already found: one more lookup costs less than 1 µs, and that way the pairs share no pointers.
- Each method opens its own transaction, unless the `Store` comes from `With(tx)`.
- `OpenAll[T]` ([tables.go](tables.go)) synchronizes all the tables in a single transaction. With `Tables[T]` embedded, `Update`/`View` give a **copy** of `T` with its `Store`s bound; within a transaction they carry on in it (they open no nested one: an error of an inner function undoes nothing by itself). A `Query` field with a tag is a `Store.By` that `OpenAll` makes, so that a wrong index name is known when the program starts; the copy of `T` has them bound too. It is a `Query` and not a type of its own because `Index` is already that of `Def`, and this way it goes wherever a query does. One that is exported and has no tag is an error: it would be empty, and fail when used.

## Changing the file format

- From 1.0 on, every 1.x opens the files of the previous ones from 1.0. Opening never converts a file: a conversion makes a copy (`Upgrade`, `goisam upgrade`, and `Restore` and `goisam recover` by themselves).
- The pager reads `oldVersion` (3) with `Options.ReadOld`, only with `ReadOnly`: its pages are the same, only the meta page is shorter. `Upgrade` is `CopyTo` from there. `IsOld` tells this `ErrVersion` apart from the others.
- **Anything that an older goisam would misread or ignore needs a bit of the features**, or a new `version` if it cannot go there: see the comment of [pager.go](internal/pager/pager.go). `incompat` if an older one cannot read it, `roCompat` if it can read but not write, `compat` only if the file is still right when an older one writes to it without knowing it. That includes a new field in the JSON of the catalog, which `json.Unmarshal` skips silently: an old program would write indexes without the new option (`roCompat` at least). `Field.Time` has no bit because it came before 1.0 and losing it does no harm: a goisam up to 0.17 that writes to the table erases it, and the next `OpenStore` sets it again.
- In every version, the magic, the version, the page size and the checksum of the meta page stay in their place, so that an old program gives `ErrVersion` and not `ErrCorrupt`. It gives it even if the other meta page is good, because that one would be an old state.
- `testdata/v0.9.0.*` were made by the published 0.9.0 ([testdata/format.go](testdata/format.go)). `TestOldFile` and `TestOldFiles` read them, write on them and check them. **They are never made again**: each new version of the format adds its own.

## Contract of the public API

- The root package only adds `DB` and `Tx`; `Table`, `Cursor`, `Def`... are aliases of the types of `internal/table`; all the layers are in `internal/`, so only `goisam` is API. A new error that the user has to check must be re-exported in `goisam.go`. The messages of all the layers begin with `goisam:`, because the user only sees `goisam`.
- `goisam.ErrCorrupt` is `damage.ErrCorrupt`, which is also `pager.ErrCorrupt`. The corruption errors of the other layers are made with `damage.New`: each one has its own message, and `errors.Is` matches them with `ErrCorrupt` wherever they are returned, also within a transaction.
- Calling `Update` or `Close` from within an `Update`, or using a `Store` without `With` there (also to read), gives `ErrNeedWith` right away, and never `ErrBusy`: that one means that trying again can work. It is detected by the goroutine number (`goroutineID`, 1.5 µs: it is only computed on each `Update` and when there is one open); the iterators (`All`, `Keys`, `Join`, `JoinMany`) keep it when they are made, because `iter.Pull` walks them from another goroutine (one made before the `Update` and pulled inside is not detected); from another goroutine, writing gives `ErrBusy` after `Options.BusyTimeout` (30 s by default; negative = no limit). `Stats`, `View` and `Check` can be called there, and they see the last committed state.
- `Options.Logger` ([watch.go](watch.go)): `UpdateContext` and `ViewContext` take the time only if there is one, and write the line when the transaction has ended, so that a slow handler does not hold the write turn. `caller` looks for the first line of the stack outside this package, and gives it also as the source of the record. `pager.Options.OnFail` is called from `fail`, perhaps with the turn held: that is why the handler cannot use the database. The counters of `Stats` are always there: they cost 30 to 40 ns per read transaction, and the clock is read without `Pager.mu`, which with 8 goroutines reading made them 10% slower. The open readers are a list in the order they began, so the oldest one is known without looking for it.
- `DB.CopyTo` ([copy.go](copy.go), `table.Copy`) copies the trees key by key to a new file, in transactions of `copyBatch` bytes so as not to have everything in memory. It writes to `path.tmp` and renames it at the end; it never overwrites anything. It does not rewrite the records: the data of fields removed with `DropField` is still there.
- `DB.Backup` ([backup.go](backup.go)) is `CopyTo` with the date in the name, `Check` of the copy, gzip (which is read back) before giving it its final name, and cleanup. `Restore` is the inverse: it also takes copies that are not compressed, checks the result and never overwrites. `Open` recognises a compressed backup only to say so, instead of `ErrCorrupt`. It must never delete any backup if the new one did not go well, nor anything that does not have exactly its name format, nor the one it has just made.
- `show` ([cmd/goisam/show.go](cmd/goisam/show.go)) is for people: its format can change, unlike that of `dump`. All text from the file (values and names) must go through `clean`, because it could carry commands for the terminal.
- `struct` ([cmd/goisam/structgen.go](cmd/goisam/structgen.go)) writes the tags so that `newModel` gives back exactly the same `Def`: positions only when the fields of a key are not in the order of the struct, `index` without a name only for an index of one field with its name. It cannot know `json` from the definition, nor `time.Time` if the file has no `Field.Time`, and guesses them from up to 100,000 records. `TestStruct` compiles what it writes and opens the file with it and `ReadOnly`: any tag that does not match makes `OpenAll` fail. A change to the tags in `model.go` must go through it.
- `recover` ([cmd/goisam/recover.go](cmd/goisam/recover.go), `table.Salvage`) is only in the tool. `pager.Salvage` opens the file without the free list or the whole length, and gives up to two states: that of the last commit and, if its meta is there, the one before. `btree.Salvage` skips the subtrees that cannot be read and gives their range of keys. For what is lost, the indexes tell which keys there should be (`Exact` if one of them could be read whole), and the state before is looked at only in those ranges. A page of that state can have been reused by a writer that died, and its checksum is good: since format 4 each page carries the txid that wrote it, and `Snapshot.Read` refuses the ones newer than the state. Each record must still be in the range of its page and match its key, for the files of format 3 and for what the txid does not see. **It never looks for loose pages**, which would bring back deleted or old records. `TestSalvageEachPage` damages all the pages one by one, and everything that did not need the damaged one must be there; it and `TestSalvageMany` run on the file of format 3 of testdata and on the same data in format 4, with a state before. `TestSalvageReusedPage` rewrites leaves of the state before as a writer that died would (same keys, good checksum, later txid): only the txid stops them. `FuzzFile` calls it too.
- `DB.Dump` ([dump.go](dump.go)) and `Load` ([load.go](load.go)) are what the tool's `dump` and `load` do, so that programs can export and import too. `Load` removes the references while loading and sets them again (and checks them) at the end, because the tables and the records can come in any order. It is the inverse of `dump`: a format change must be made on both sides. In a new file it works in batches under a temporary name, `.load`, and then makes a compact copy with `CopyTo`, because loading in the order of the key leaves the pages half full; in an existing one, in a single transaction. A dump begins with `{"dump":{"format":1}}` and ends with `{"end":{"tables":…,"records":…}}`; once `load` has seen the first, it demands the second with the right counts, so that a dump cut at the end of a line does not load silently. A record cannot look like them: the value of a field is never an object, except `{"base64":…}`. The `dump` includes the counter (`last_serial`) and keeps neither the page size nor the dropped fields.

## `keyenc` conventions

- No encoded value is a prefix of another of the same type: that is why they can be concatenated without separators and descending order is the complement of the bytes.
- `-0` and `+0` are encoded the same; so are all `NaN`s, which sort after `+Inf`.
- Strings/bytes: `0x00` is escaped as `0x00 0xFF`; terminator `0x00 0x01`.
- `Spec.Encode` with fewer values than fields gives a key prefix (for `Seek` and range walks).
- `Field.Nullable` puts a marker byte before the value (`0x00` = NULL, `0x01` = value); without `Nullable`, the encoding does not change.
- `Field.Text` encodes a `String` simplified with `Fold` ([keyenc/fold.go](internal/keyenc/fold.go)): lower case, without accents. **`Fold` can never change** for any character, because the stored indexes depend on it; `TestFoldIsStable` checks it, also between Go versions. That is why it only lower-cases closed Unicode blocks. Text cannot be in the primary key or serve a field with `Ref`.
- `Spec.EncodePrefix` removes the terminator of the last `String` field: it is a prefix of the keys with a string that begins that way, also if it is descending. Cursors apply it when the last value is a `table.Prefix`; `Get` and `Delete` reject it.
- To store, `Encode` (with a size limit); to search, `EncodeSearch` and `EncodePrefix` (without it): a value that is too long is not found, and that is not an error.
- `Spec.PrefixLen` tells where the fields end: it is used to separate the primary key from the end of an index entry.
- There is no date type: `Store` stores `time.Time` as an `Int64` in microseconds, and `Field.Time` only says so.

## How to work on it

- Language of the code (names, comments, errors, messages), of this document and of the commits: **English**. The README and the guide are in **English, Catalan and Spanish** ([docs/en](docs/en/README.md), [docs/ca](docs/ca/README.md), [docs/es](docs/es/README.md)): a change in one must be made in all three. The code of the examples is the same, with the comments translated.
- Tests: `go test ./...`. Before considering anything done: `go vet ./...` and `go test -race ./...`.
- Speed with a real disk: `TMPDIR=$HOME go test -run xxx -bench Disk .` (`/tmp` is usually memory). Tests that make the file grow must have a page limit.
- Comparison with bbolt and SQLite: [compare/](compare/README.md), which is another module because it has dependencies. `go test ./...` from the root does not touch it: if the API changes, check it with `cd compare && go vet .`.
- Volume test ([volume_test.go](volume_test.go)): `GOISAM_VOLUME=100000 TMPDIR=$HOME go test -run Volume -v -timeout 2h .` (5 million records, a minute and a half, less than 1 GB of disk). With 500,000 it is 25 million, 11 minutes and 4 GB. It shows whether some operation uses memory in proportion to the file.
- Fuzzing: `go test . -run xxx -fuzz FuzzFile -fuzztime 5m`, and likewise `FuzzSchema` (`./internal/table`), `FuzzDecode` (`./internal/record`), `FuzzSpecDecode`, `FuzzBytes` and `FuzzConsumeBytes` (`./internal/keyenc`). `FuzzFile` ([fuzz_test.go](fuzz_test.go)) changes one page of a small file that has every kind of page and **fixes its checksum**, because otherwise almost every change would be caught before anything looks at the page; then it reads, modifies, copies and checks the database. Whatever a page says, the result must be an error, never a panic, a hang or running out of memory. Without `-fuzz`, `go test` runs one seed for each page.
- Each new layer must be validated like the previous ones: unit tests + **a random model test** against a simple in-memory model + **simulated crashes** (restoring the old meta page after a commit). To check that the tests are useful, break the code on purpose (mutation) and verify that some test fails.
- If a test can hang with a `WriteTx` open, ensure an automatic `Rollback` with `t.Cleanup`.
- MIT license. The CI ([.github/workflows/test.yml](.github/workflows/test.yml)) tests the two versions of Go that Go itself supports (`oldstable` and `stable`) on Linux, macOS and Windows. When a new Go comes out, `go.mod`, the README and the first page of the guide move on to the older of the two, in the next version of goisam. Locally: `GOTOOLCHAIN=go1.26.0 go test ./...` and `GOARCH=386 go test ./...`.
- Without a Windows at hand, the tests can be run with Wine: `GOOS=windows go test -c -o pager.exe ./internal/pager`, and run it in a Fedora container with `wine-core`. The first `wine` sets up the environment and hangs (`rundll32 ... InstallHinf` at 100%): wait for about 6 minutes, kill all the Wine processes and write `disable` to `~/.wine/.update-timestamp`. It has found two bugs that do not show up on Linux. But Wine does not prevent reading a locked range, and Windows does.
- Any change to the commit or to the free list must go through the power cut simulator for a good while: `GOISAM_STRESS=30s go test -run PowerLoss ./internal/pager`. `GOISAM_SEED` is the first seed: several processes can each try different cases.
- If the API or the behavior changes, update the guide. Each exported function, method and type has an entry with an example in [page 12](docs/en/12-reference.md), the reference, and in its index. [docs/docs_test.go](docs/docs_test.go) compiles all the fragments (with `Client`, `Invoice`, `Line` and `Shop` predefined), runs the complete programs, compares their output with the `text` block that follows them, checks the links, and checks that the three languages have the same code.
- Dependencies: only the Go standard library.
