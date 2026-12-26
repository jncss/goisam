# 7. The file

**English** · [Català](../ca/07-file.md) · [Español](../es/07-file.md)

The whole database is in a single file. The name and the extension are up to you.

## Opening and closing

```go
db, err := goisam.Open("data.db", nil)
if err != nil {
	return err
}
defer db.Close()
```

Open it once when the program starts. Opening and closing it for each operation is much
slower.

If the program ends without calling `Close`, or is cut short, nothing happens: the file
stays as it was at the last commit, and no recovery is needed.

## Options

```go
db, err := goisam.Open("data.db", &goisam.Options{
	MustExist:   true,
	BusyTimeout: time.Minute,
})
```

| Option | Default | What it does |
|---|---|---|
| `MustExist` | `false` | Gives an error if the file, or [a table](#mustexist), does not exist, instead of creating it |
| `ReadOnly` | `false` | Opens it only for reading: whatever writes gives `ErrReadOnly` |
| `Shared` | `false` | Lets other processes open it at the same time |
| `BusyTimeout` | 30 s | How long an `Update` waits for another one to finish (negative = no limit) |
| `CachePages` | 32 MB | Pages kept in memory for reading. It is given in pages: with 4 kB ones, 8192 |
| `TxPages` | 64 MB | Modified pages that an `Update` keeps in memory before it starts writing them |
| `FileMode` | `0600` | Permissions when creating it |
| `PageSize` | 4096 | Page size when creating it. It rarely needs to be touched |
| `SyncEvery` | `0` | Does not make each `Update` wait for the disk: [they reach it together](#syncevery), about this long later at most |
| `Logger` | `nil` | Where to tell [what goes slowly](#logger), and at once if the disk fails |
| `SlowTx` | 1 s | How long an `Update` or a `View` takes to be told to `Logger` (negative = never) |
| `NoSync` | `false` | Does not wait for the disk. Only for [tests](09-recipes.md#tests) |

With `NoSync`, a power cut can damage the whole file, not just lose the last changes.

With `ReadOnly`, the file is not created if it does not exist, and nothing can write to it, not
even by mistake. It is for a backup you have restored, a file on a disk that cannot be written to,
or a program that only looks. `OpenStore` and `OpenAll` work if the tables already match the
structs. Without `Shared`, nobody else can open the file meanwhile; to read alongside a program
that writes, add `Shared`. The `goisam` tool opens it like this for `show`, `check`, `dump`,
`compact` and `backup`.

### `MustExist`

With `MustExist`, neither the file nor its tables are created. It is to be sure that a file is the
one you expect, like a backup that somebody has just given you:

```go
db, err := goisam.Open("restored.db", &goisam.Options{MustExist: true})
if err != nil {
	return err
}
defer db.Close()
shop, err := goisam.OpenAll[Shop](db)
if errors.Is(err, goisam.ErrNoTable) {
	return errors.New("this is not a database of the shop")
}
```

- If a table is missing, `OpenStore` and `OpenAll` give `ErrNoTable`, with its name, and change
  nothing.
- The tables that are there [are adapted](02-structs.md#changing-the-struct-later-on) to your
  structs as always, also with `was`. To change nothing at all, use `ReadOnly`.
- **If you add a table to your program later on, `MustExist` will not create it.** For the file that
  the program works with every day, open it without `MustExist`.
- `tx.CreateTable` and `db.Load` do create tables.

### `SyncEvery`

Normally each `Update` waits until its data is on disk. With `SyncEvery` it returns right away, and
what has been committed reaches the disk together, about this long later at most:

```go
db, err := goisam.Open("data.db", &goisam.Options{SyncEvery: 100 * time.Millisecond})
```

With small changes it is some 100 times faster: here are [the figures](#speed). In exchange:

- **If the program dies or the power goes out, the last changes are lost**: with 100 ms, those of
  the last tenth of a second or so, and somewhat more if the disk is slow.
- **The file is not damaged.** It is as after one of the previous `Update`s, whole: there is never
  half of one, nor one without those before it.
- `Close` waits for everything, so a program that ends normally loses nothing. Make sure that it is
  called also when the program is stopped with a signal.
- The others see each change right away, before it is on disk.
- The file can take more space, because what is on disk is not reused until the next time.
- If the disk fails, the `Update`s that had already returned do not know, but [`Logger`](#logger) does. `Sync`, `Close` and the
  following `Update`s give [`ErrFailed`](08-errors.md#disk-problems).
- If 64 MB are written before that time, the `Update` that reaches them waits for the disk.
- It cannot be used with `Shared`. With `ReadOnly`, with `NoSync` and in memory it changes nothing.

For a change that must not be lost, like a payment, wait with `Sync`:

```go
if err := clients.Insert(&Client{Name: "Anna"}); err != nil {
	return err
}
if err := db.Sync(); err != nil { // now it is on disk, with everything before it
	return err
}
```

### `Logger`

With a `Logger`, goisam writes a line for each `Update` or `View` that takes longer than `SlowTx`,
also those that a `Store` or a query make on their own. It says which line of your program made it:

```go
db, err := goisam.Open("data.db", &goisam.Options{
	Logger: slog.Default(),
	SlowTx: 500 * time.Millisecond,
})
```

```text
WARN goisam: slow Update at=shop/web.go:88 total=901ms wait=0s run=901ms commit=0s
WARN goisam: slow Update at=shop/shop.go:243 total=907ms wait=901ms run=0s commit=6ms
```

In an `Update` it also says where the time went. Here the second one was not slow: it waited for the
first.

| If it is high | It means | What to do |
|---|---|---|
| `wait` | Another `Update` had the turn | Find the one with a high `run`, and make it shorter |
| `run` | Your function takes long | See with [`Explain`](04-queries.md#slow-queries) whether an index is missing |
| `commit` | The disk is slow, or there is a lot to write | Group the writes, or [`SyncEvery`](#syncevery) |

- If it ended with an error, it is there too, in `err`.
- A `View` that walks a query includes what your loop does with each record.
- `CheckContext`, `CopyTo` and `Backup` are not told: they are expected to take long.
- If the disk fails, an error is written right away. With `SyncEvery` it is the only way to know
  before the next `Update`.
- Your `slog` handler must not use the same database.

[`DB.Stats`](12-reference.md#dbstats) counts what has been done since the file was opened: reads,
writes, how long they have waited for the turn (`TurnWait`) and for the disk (`SyncTime`), and how
many gave `ErrBusy`. `OldestRead` finds a `View` that never ends, which makes the file grow. To see it
from outside, `expvar` is enough:

```go
s := db.Stats()
if s.OldestRead > time.Minute {
	log.Printf("%d reads open, the oldest one for %v", s.OpenReads, s.OldestRead)
}
expvar.Publish("goisam", expvar.Func(func() any { return db.Stats() })) // in /debug/vars
```

## In memory

`OpenMemory` creates an empty database without any file. It is for
[tests](09-recipes.md#tests) and for temporary data that you want to search with indexes:

```go
db, err := goisam.OpenMemory(nil)
if err != nil {
	return err
}
defer db.Close() // all the data is lost here
```

- Everything works the same: tables, indexes, transactions and several goroutines at once.
- Each call gives a different database. Pass `db` to whoever has to use it.
- All of it has to fit in memory, and the memory of what you delete is reused, but not given
  back until `Close`.
- To keep it, `CopyTo`, `Backup` and `Dump` save it to a file, as with any other.
- `Shared`, `ReadOnly` and `MustExist` need a file: with them it returns an error.

It can also start with data. `RestoreMemory` opens a backup, without writing anything to the disk
or changing the backup. It is for looking at it, or for trying something with real data:

```go
db, err := goisam.RestoreMemory("backups/data-20261231-235959Z.db.gz", nil)
```

And `db.Load` loads what [`dump`](#the-goisam-tool) has written, into this database or into any
other that is open:

```go
f, err := os.Open("data.json")
if err != nil {
	return err
}
defer f.Close()
_, err = db.Load(f)
```

## Several processes

Normally, if another process has the file open, `Open` gives `ErrLocked`. For several
processes to share it, **all** of them must open it with `Shared`:

```go
db, err := goisam.Open("data.db", &goisam.Options{Shared: true})
```

Everything works the same as with several goroutines: one process writes at a time, and those
that read wait for nobody. If a process dies in the middle of a write, the others go on from
the last commit.

- It works on Linux, macOS, Windows and BSD. On other systems, `Open` gives `ErrNoShared`.
- All the processes must be on the same machine. It does not work on network drives.
- A file `data.db-readers` shows up. Do not delete it while any process has the database open.
  If it is deleted, or the database is renamed, while in use, `Open` gives `ErrLocked` until all
  the processes close it. A symbolic link to the database works; a hard link does not.
- Each transaction costs a few more microseconds.

## Backups

```go
name, err := db.Backup("backups", &goisam.BackupOptions{Keep: 30})
if err != nil {
	return err
}
fmt.Println("backup made:", name) // backups/data-20261231-235959Z.db.gz
```

`Backup` makes a copy in the folder, **checks all of it**, compresses it with gzip and leaves only
the 30 newest ones.
With `nil` instead of the options it deletes none. It does not stop writes, and the copy is from the moment of the call.
With a 2 GB file it takes between one and two minutes.

- The folder must exist. It is not created because, if it were on a disk that is not mounted,
  the backups would end up somewhere else without warning.
- The date in the name is in UTC.
- With `db.BackupContext` it can be stopped, for example when the program is closing: then there is
  no new backup, and none is deleted. With `goisam backup`, press Ctrl-C.
- While it is being made, the folder needs room for the copy without compressing too.
- If the backup fails, nothing of it is left and the old ones are not touched. If the error is
  `ErrCorrupt`, most likely it is the original that is damaged: do not delete any backup.
- It only deletes files with the name of this database. If you have two with the same name, put
  them in different folders.
- A backup on the same disk is useless if the disk breaks.

To make one every day, the [shop example](../../examples/shop/main.go) does it with the
function `makeBackups`. There is also the command `goisam backup data.db backups 30`, to put in
`cron`, but **if the program is running it only works if it opens the file with `Shared`**.

`db.CopyTo(name)` only makes the copy, with the name you want and without checking it. It never
overwrites any file.

**Do not copy the file with `cp` while a program is writing to it**: the copy could come out
mixed up.

### Restoring

To go back to a backup, stop all the programs that use the file and then:

```
mv data.db data-broken.db
goisam restore backups/data-20261231-235959Z.db.gz data.db
```

From a program, with the database closed, it is `goisam.Restore(backup, "data.db")`. It checks the
whole backup and never overwrites anything: that is why the old file has to be renamed first.

To query a backup without going back to it, open it [in memory](#in-memory) with
`goisam.RestoreMemory`, or restore it with another name. As it is gzip, `gunzip`
can decompress it too.

### Recovering a damaged file

If there is a recent backup, restoring it is almost always better. `recover` is for when there is
none, or to save what was added after it:

```
$ goisam recover data.db new.db
clients: 1498 records saved
  2 records are missing:
    id=41
    id=42
invoices: 9120 records saved
1 page cannot be read: 377
incomplete: new.db has all that could be saved
```

- It does not touch the damaged file: it writes a new one, with new indexes, and checks it. Keep
  the old one anyway. No program can have it open.
- Only the records that were in the pages that cannot be read are lost. If the table has indexes, they
  tell which ones; if not, it says between which keys there could be more.
- What cannot be read is looked for as it was before the last change to the file, and it says so: those
  records can be out of date.
- If a record that others refer to is lost, those are kept and the `ref` is removed from the table.
  With `OpenStore` or `OpenAll` it will have to be fixed first, because they would set it again and give
  `ErrNoRef`.
- If a large value is damaged, the whole record is lost. If what is damaged is the definition of a
  table, the whole table can be.
- With both meta pages damaged, at the beginning of the file, nothing can be recovered.

## Space

The file does not shrink when you delete records: the space is reused. To recover it, make a
compact copy with `CopyTo` or with `goisam compact`, and replace the original with the program
stopped.

## The `goisam` tool

```
go install github.com/jncss/goisam/cmd/goisam@latest
```

| Command | What it does |
|---|---|
| `goisam show data.db` | Shows the tables: fields, indexes and how many records |
| `goisam show data.db clients` | Shows the records of a table, in columns |
| `goisam check data.db` | Checks the whole file, and tells the version of its format |
| `goisam dump data.db` | Writes all the tables as JSON, one record per line |
| `goisam dump data.db clients` | Only one table |
| `goisam load new.db data.json` | Loads what `dump` has written |
| `goisam compact data.db new.db` | Makes a copy without free space |
| `goisam drop data.db logs` | Drops the table `logs` with all its records. There is no undo |
| `goisam clear data.db logs` | Deletes all the records of `logs`, and leaves the table empty |
| `goisam rename data.db customers clients` | Changes the name of a table, and the `ref` that point to it |
| `goisam struct data.db` | Writes the [Go structs](#generating-the-structs) of the tables |
| `goisam backup data.db backups 30` | Makes a [backup](#backups) and keeps the 30 newest ones |
| `goisam restore backups/data-….db.gz new.db` | [Gets the database back](#restoring) from a backup |
| `goisam recover data.db new.db` | [Saves what it can](#recovering-a-damaged-file) of a damaged file |
| `goisam upgrade old.db new.db` | Converts a file of the [previous version of the format](11-file-format.md#versions-of-the-format) |

### Looking at the data

```
$ goisam show data.db clients city=Vic
id  name         email              city
──  ───────────  ─────────────────  ────
 1  Anna Puig    anna@example.com   Vic
 3  Marta Serra  marta@example.com  Vic

2 records
```

| To see | |
|---|---|
| The last five invoices, from the end | `goisam show data.db invoices -r -n 5` |
| Those of one day | `goisam show data.db invoices date~2026-12-31` |
| A whole record, without shortening anything | `goisam show data.db clients id=2` |
| Those that contain a text, ignoring accents and case | `goisam show data.db clients name~puig` |
| Those without an email | `goisam show data.db clients email=NULL` |
| All of them, sorted by an index | `goisam show data.db clients -i name -n 0` |

- Unless told otherwise, it shows 20.
- `field=value` uses an index if there is one that begins with the field. `field~text` has to
  look at all the records.
- If a value has spaces, put it in quotes: `"name=Anna Puig"`.
- Dates are stored as numbers, and the tool does not know which fields are dates: that is what
  `-t` is for. They are shown in UTC.
- It only reads. Like the other commands, if a program has the file open it only works if it
  opened it with `Shared`.

To process the data with another program, use `dump`.

### Exporting and importing

`load` creates the file and the missing tables. If a table is already there, it must have the
same definition, and the records are added to it. If there is any error, it tells the line and
loads nothing.

`dump` begins with a line `{"dump":{"format":1}}` and ends with another that says how many tables
and records it has, `{"end":{"tables":2,"records":358}}`. If a file has been cut, `load` notices
and loads nothing. Without these lines, as in a file written by hand or by goisam 0.12 or
earlier, it loads all there is. A new file comes out compact, like that of `compact`.

From a program, it is `db.Dump(w)` and `goisam.Load(path, r)`, or `db.Load(r)` if the database is
already open: see
[the reference](12-reference.md#dbdump).

To check the file from a program there is `db.Check()`.

### Generating the structs

If you have a file but not the program that made it, `struct` writes the Go structs of its
tables, with the tags that make them, and the struct for
[`OpenAll`](05-transactions.md#without-with-openall):

```
$ goisam struct data.db > tables.go
```

```
// Client is a record of the table "clients".
type Client struct {
	ID    int64     `goisam:"id,key,serial"`
	Name  string    `goisam:"name,index:text"`
	City  *string   `goisam:"city,index"`
	Since time.Time `goisam:"since"`
}

// Data has all the tables. Open it with goisam.OpenAll[Data](db).
type Data struct {
	goisam.Tables[Data]
	Clients *goisam.Store[Client] `goisam:"clients"`
}
```

- The structs open the file without changing anything. You can rename the types and the
  fields, but not the tags.
- The file does not keep what the Go types were. Integers are `int64` or `uint64`, and
  decimals `float64`. If all those of a string are JSON, it writes `json.RawMessage` with
  `json`, and a comment says so: check it. The dates are noted in the file; if it is from before
  0.18 and no program has opened it since, they are guessed in the same way.
- `-typed` also writes methods with types, which the compiler checks: `shop.Client(7)`
  instead of `shop.Clients.Get(7)`, `shop.ClientsByCity("Vic")`, `shop.InvoiceClient(&inv)`
  and `shop.ClientInvoices(7)` for the references, and constants with the names of the tables
  and the indexes.
- `-package` gives the name of the package (`main`), and `-name` that of the struct with all
  the tables (that of the file: `Data` for `data.db`).

## Speed

Each commit waits until the data is really on disk, and that costs a few milliseconds. Everything
else costs microseconds. Therefore, **group your writes**, or use
[`SyncEvery`](#syncevery) if you can lose the last ones:

| Operation | Records per second |
|---|---|
| Insert, 1 per commit | 120 to 370 |
| The same, from 8 and from 32 [goroutines at once](05-transactions.md#goroutines) | 330 to 590, and 1,700 to 1,900 |
| Insert, 1 per commit, with `SyncEvery` of 100 ms | 25,000 |
| Insert, 100 per commit | 30,000 |
| Insert, 200,000 in one commit | 440,000 |
| Random `Get` | 780,000 |
| Walk the whole table | 3,900,000 |

Measured with an NVMe SSD, small records and one index. To repeat it on your disk:
`TMPDIR=$HOME go test -run xxx -bench Disk .`

More advice:

- To load millions of records, commit every 10,000 or so: a very large transaction leaves
  everybody else waiting to write.
- Many reads in a row go better within a single `View`.
- Each index makes writes slower. Do not add those you do not use.
- Inserting in primary key order, as happens with `serial`, is faster and takes less space.

## Large files

Measured with clients, invoices and lines, four indexes and writing about 10,000 records per
commit:

| | 5 million records | 25 million |
|---|---|---|
| File size | 0.4 GB | 2 GB |
| Insert, per record, at the end | 8 µs | 12 µs |
| Random `Get` | 2 µs | 4 µs |
| Find the 10 invoices of a client | 13 µs | 24 µs |
| Change a record, with its commit | 12 ms | 11 ms |
| Add an index to 4 and to 20 million lines | 3 s | 16 s |
| `Check` | 12 s | 94 s |
| `CopyTo` | 4 s | 24 s |

These reads come from the memory of the operating system. The first time, or if the file does not
fit there, the disk access has to be added: with 25 million, a `Get` took 24 µs.

- **Memory does not depend on the file.** With 25 million records, the program uses between 50 and 90 MB.
  A very large `Update` does not use more: once it has modified `TxPages` pages, it writes them to
  the file as it goes, and they are not seen until it is committed. Adding an index to 20 million
  records needed 270 MB.
- **Very large deletions do need it**, because everything that must go has to be known before
  starting: 560 MB for 2.5 million records. With less memory, do it in chunks, for example with
  `From` and `To`. It is slower, and if it is cut halfway, the chunks already done stay deleted.
- If you have memory to spare, raising `TxPages` can make very large `Update` calls faster.
- Add the indexes from the start, if you already know that you will want them.
- The file never shrinks: deleted space is reused. With a lot of free space, each commit is
  slower; `goisam compact` fixes it.
- `CachePages` helps if the data that you use most fits there: reading a page from the memory of
  the operating system costs about 1 µs. With a 33 MB file, finding the 10 invoices of a client
  takes 22 µs with 8 MB and 10 µs with the default 32 MB. With a 2 GB file, it is not noticed. Go
  can take up to about twice that memory; to use less, lower it.

To repeat it: `GOISAM_VOLUME=100000 TMPDIR=$HOME go test -run Volume -v -timeout 2h .`

Next: [Errors and limits](08-errors.md).
