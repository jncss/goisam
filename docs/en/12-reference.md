# 12. Reference

**English** · [Català](../ca/12-reference.md) · [Español](../es/12-reference.md)

All the functions and types of the package, each one with an example. The other pages explain how to
use them together; this one is for finding a specific one.

In the examples, `db` is an open database, `clients`, `invoices` and `lines` are `Store`s of the
structs `Client`, `Invoice` and `Line`, `shop` is a struct with all the tables, as in
[`OpenAll`](#openall), and `ctx` is a `context.Context`.

## Index

**[The database](#the-database)**

| Function | What it does |
|---|---|
| [`Open`](#open) | Opens the file, or creates it if it does not exist. |
| [`OpenMemory`](#openmemory) | Creates an empty database in memory, without any file. |
| [`Options`](#options) | How to open the file: cache, permissions, `Shared` for several processes, `ReadOnly`... |
| [`DB.Update`](#dbupdate) | Runs `f` in a write transaction. |
| [`DB.View`](#dbview) | Runs `f` in a read transaction: everything it reads is from the same moment. |
| [`DB.UpdateContext`](#dbupdatecontext) | `Update` that stops when `ctx` ends: while it waits for the turn, while it reads and before the commit. |
| [`DB.ViewContext`](#dbviewcontext) | `View` whose queries stop when `ctx` ends. |
| [`Tx.Context`](#txcontext) | The context of `UpdateContext` or `ViewContext`, or `context.Background()`. |
| [`DB.Close`](#dbclose) | Closes the file. |
| [`DB.Check`](#dbcheck) | Reads the whole file and checks it: checksums, structure and indexes. |
| [`DB.CheckContext`](#dbcheckcontext) | `DB.Check` that stops when `ctx` ends. |
| [`DB.Sync`](#dbsync) | With `SyncEvery`, waits until everything is on disk. |
| [`DB.Stats`](#dbstats) | Internal counters: pages, free space, cache, version of the format... |
| [`DB.CopyTo`](#dbcopyto) | Copies the database to a new compact file, while it is in use. |
| [`DB.CopyToContext`](#dbcopytocontext) | `DB.CopyTo` that stops when `ctx` ends. |
| [`DB.Backup`](#dbbackup) | Makes a compressed and checked backup in a folder. |
| [`DB.BackupContext`](#dbbackupcontext) | `DB.Backup` that stops when `ctx` ends. |
| [`BackupOptions`](#backupoptions) | Options of `Backup`: `Keep` is how many backups of the database to keep, counting the new one; the oldest are deleted (0 = none). |
| [`Restore`](#restore) | Creates a database from a backup. |
| [`RestoreContext`](#restorecontext) | `Restore` that stops when `ctx` ends. |
| [`RestoreMemory`](#restorememory) | Opens a backup in memory, without writing any file. |
| [`Upgrade`](#upgrade) | Converts a file of the previous version of the format into a new one. |
| [`UpgradeContext`](#upgradecontext) | `Upgrade` that stops when `ctx` ends. |
| [`DB.Dump`](#dbdump) | Writes the tables as JSON, one object per line, while the database is in use. |
| [`Load`](#load) | Loads what `Dump` writes, into a new database or one that exists. |
| [`DB.Load`](#dbload) | Loads what `Dump` writes into this database, while it is in use. |
| [`LoadStats`](#loadstats) | What `Load` has loaded: tables and records. |

**[Tables with structs](#tables-with-structs)**

| Function | What it does |
|---|---|
| [`OpenStore`](#openstore) | Opens a table to keep `T` structs, and creates it or adapts it to `T`. |
| [`OpenAll`](#openall) | Opens all the tables of a struct that embeds `Tables`, in a single transaction. |
| [`Tables.Update`](#tablesupdate) | Like `DB.Update`, but `f` receives the tables already in the transaction. |
| [`Tables.View`](#tablesview) | Like `DB.View`, with the tables already in the transaction. |
| [`Tables.UpdateContext`](#tablesupdatecontext) | `Tables.Update` with a context, like `DB.UpdateContext`. |
| [`Tables.ViewContext`](#tablesviewcontext) | `Tables.View` with a context, like `DB.ViewContext`. |
| [`Tables.With`](#tableswith) | The tables bound to a transaction that is already open. |
| [`Store.With`](#storewith) | The same table bound to a transaction. |
| [`Validator`](#validator) | If the struct has this method, it is called before saving each record. |

**[Records](#records)**

| Function | What it does |
|---|---|
| [`Store.Insert`](#storeinsert) | Adds records, all of them or none. |
| [`Store.Get`](#storeget) | The record with this primary key, or `ErrNotFound`. |
| [`Store.Exists`](#storeexists) | Whether there is a record with this primary key, without reading it. |
| [`Store.Update`](#storeupdate) | Replaces the records that have the same primary key, or returns `ErrNotFound`. |
| [`Store.Modify`](#storemodify) | Reads a record, changes it with `f` and saves it, without anybody being able to change it in between. |
| [`Store.Upsert`](#storeupsert) | Replaces the records that are already there and inserts the others. |
| [`Store.Delete`](#storedelete) | Deletes the record with this primary key. |
| [`Store.Clear`](#storeclear) | Deletes all the records at once, without reading them, so it needs no memory. |

**[Queries](#queries)**

| Function | What it does |
|---|---|
| [`Store.All`](#storeall) | Walks all the records in primary key order. |
| [`Store.By`](#storeby) | Starts a query in the order of an index. |
| [`Store.Where`](#storewhere) | Starts a query with the records that satisfy `f`. |
| [`Store.OrderBy`](#storeorderby) | Starts a query with all the records, sorted in memory. |
| [`Query.Eq`](#queryeq) | The records with these values in the first fields of the index. |
| [`Query.Prefix`](#queryprefix) | The records with a string that begins like the last value. |
| [`Query.From`](#queryfrom) | From these values on, inclusive. |
| [`Query.To`](#queryto) | Up to these values, inclusive. |
| [`Query.After`](#queryafter) | After these values, without them. |
| [`Query.Before`](#querybefore) | Before these values, without them. |
| [`Query.AfterRecord`](#queryafterrecord) | The records that come after `rec` in the order of the query. |
| [`Query.Where`](#querywhere) | Among the records of the query, those that satisfy `f`. |
| [`Query.OrderBy`](#queryorderby) | Sorts the records in memory. |
| [`Asc`](#asc) | A comparison for `OrderBy`, from smallest to largest. |
| [`Desc`](#desc) | A comparison for `OrderBy`, from largest to smallest. |
| [`Fold`](#fold) | Lower case and without accents, as `text` indexes do. |
| [`Query.Reverse`](#queryreverse) | Reverses the order of the results. |
| [`Query.Limit`](#querylimit) | At most `n` records, the first ones after filtering and sorting. |
| [`Query.WithContext`](#querywithcontext) | Makes the query stop, with `ctx.Err()`, when `ctx` ends. |
| [`Query.All`](#queryall) | Walks the records of the query. |
| [`Query.Slice`](#queryslice) | All the records of the query, in a slice. |
| [`Query.First`](#queryfirst) | The first record of the query, or `ErrNotFound`. |
| [`Query.Count`](#querycount) | How many records the query has. |
| [`Query.Keys`](#querykeys) | The values of the index followed by those of the primary key, without reading the records, which is faster. |
| [`Query.Explain`](#queryexplain) | Runs the query and tells how many records it has read and returned. |
| [`Plan.String`](#planstring) | The result of `Explain` in one line. |
| [`Query.Update`](#queryupdate) | Changes all the records of the query with `f`, in one transaction. |
| [`Query.Delete`](#querydelete) | Deletes all the records of the query, or none. |

**[Totals](#totals)**

| Function | What it does |
|---|---|
| [`Sum`](#sum) | Adds up a value of each record. |
| [`Summarize`](#summarize) | Like `Sum`, and also how many there are, the smallest, the largest and the average (`Mean`). |
| [`Summary.Mean`](#summarymean) | The average of a `Summary`, or 0 if there are no records. |
| [`GroupBy`](#groupby) | A `Summary` for each value of `key`. |
| [`CountBy`](#countby) | How many records there are for each value of `key`. |

**[Relations](#relations)**

| Function | What it does |
|---|---|
| [`Join`](#join) | Each record of the query with the one that its field `ref` refers to. |
| [`JoinMany`](#joinmany) | Each record of the query with all those of `from` that refer to it. |

**[Tables without structs](#tables-without-structs)**

| Function | What it does |
|---|---|
| [`Tx.CreateTable`](#txcreatetable) | Creates an empty table from a `Def`, with its `Field`s, `Key` and `Index`es. |
| [`Tx.Table`](#txtable) | Opens a table, or returns `ErrNoTable`. |
| [`Tx.Tables`](#txtables) | The names of all the tables, sorted. |
| [`Tx.DropTable`](#txdroptable) | Drops a table with all its data. |
| [`Tx.RenameTable`](#txrenametable) | Changes the name of a table without touching its data. |
| [`MaxName`](#maxname) | The maximum length, in bytes, of the name of a table, a field or an index. |
| [`Table.Insert`](#tableinsert) | Adds a record. |
| [`Table.InsertSerial`](#tableinsertserial) | Like `Insert`, and returns the number that the `Serial` field has got. |
| [`Table.Get`](#tableget) | The record with this primary key, or `ErrNotFound`. |
| [`Table.Update`](#tableupdate) | Replaces the record with the same primary key, or returns `ErrNotFound`. |
| [`Table.Upsert`](#tableupsert) | Inserts the record or replaces the one with the same primary key. |
| [`Table.Delete`](#tabledelete) | Deletes the record with this primary key, or returns `ErrNotFound`. |
| [`Table.DeleteAll`](#tabledeleteall) | Deletes several records at once, or none. |
| [`Table.Clear`](#tableclear) | Deletes all the records at once, without reading them. |
| [`Table.Columns`](#tablecolumns) | The names of the fields, in the order of the records. |
| [`Table.Def`](#tabledef) | The whole definition: fields, key and indexes. |
| [`Table.AddField`](#tableaddfield) | Adds a field at the end, without rewriting any record. |
| [`Table.DropField`](#tabledropfield) | Removes a field that is not in any key. |
| [`Table.RenameField`](#tablerenamefield) | Changes the name of a field without touching the data. |
| [`Table.AddIndex`](#tableaddindex) | Creates an index and fills it. |
| [`Table.DropIndex`](#tabledropindex) | Drops an index. |
| [`Table.RenameIndex`](#tablerenameindex) | Changes the name of an index, without rebuilding it. |
| [`Table.AddRef`](#tableaddref) | Makes a field have to hold the primary key of a record of `target`. |
| [`Table.DropRef`](#tabledropref) | Removes the reference of a field. |
| [`Table.SetTime`](#tablesettime) | Tells whether an `Int64` field is a date. |
| [`Table.LastSerial`](#tablelastserial) | The last number of the `Serial` field, or 0. |
| [`Table.AdvanceSerial`](#tableadvanceserial) | Makes the numbering go on after `n`. |
| [`Table.Cursor`](#tablecursor) | A cursor on an index (`""` = primary key), without a position. |

**[Cursors](#cursors)**

| Function | What it does |
|---|---|
| [`Cursor.First`](#cursorfirst) | Goes to the first record. |
| [`Cursor.Last`](#cursorlast) | Goes to the last record. |
| [`Cursor.Next`](#cursornext) | Moves to the next record. |
| [`Cursor.Prev`](#cursorprev) | Moves to the previous record. |
| [`Cursor.Seek`](#cursorseek) | Goes to the first record that matches `vals` or comes after it. |
| [`Cursor.SeekGT`](#cursorseekgt) | Goes to the first record after all those that match `vals`. |
| [`Cursor.SeekLE`](#cursorseekle) | Goes to the last record that matches `vals` or comes before it. |
| [`Cursor.SeekLT`](#cursorseeklt) | Goes to the last record before all those that match `vals`. |
| [`Cursor.Valid`](#cursorvalid) | Whether the cursor is on a record. |
| [`Cursor.Row`](#cursorrow) | Reads the current record. |
| [`Cursor.Key`](#cursorkey) | The values of the current key without reading the record, which is faster. |
| [`Cursor.Matches`](#cursormatches) | Whether the first fields of the current key are exactly `vals`. |
| [`Cursor.Compare`](#cursorcompare) | Compares the current key with `vals`: negative if it comes before, 0 if it matches and positive if it comes after. |
| [`Cursor.Err`](#cursorerr) | The error of the last operation. |
| [`Prefix`](#prefix) | The beginning of a string, to search with a cursor. |

**[Errors](#errors)**

| Function | What it does |
|---|---|
| [`ConflictError`](#conflicterror) | With `ErrDuplicate`, `ErrNoRef` and `ErrInUse`, which table and which fields have caused it. |

## The database

Explained in [The file](07-file.md) and [Transactions](05-transactions.md).

### `Open`

`func Open(path string, opts *Options) (*DB, error)`

Opens the file, or creates it if it does not exist. `nil` gives the default options.

```go
db, err := goisam.Open("data.db", nil)
if err != nil {
	return err
}
defer db.Close()
```

### `OpenMemory`

`func OpenMemory(opts *Options) (*DB, error)`

Creates an empty database in memory, without any file. `Close` loses all the data. See
[In memory](07-file.md#in-memory).

```go
db, err := goisam.OpenMemory(nil)
if err != nil {
	return err
}
defer db.Close() // the data is lost here
```

### `Options`

`type Options struct`

How to open the file: cache, permissions, `Shared` for several processes, `ReadOnly`... The fields are listed in [Options](07-file.md#options).

```go
db, err := goisam.Open("data.db", &goisam.Options{
	MustExist:   true,        // create neither the file nor the tables
	Shared:      true,        // other processes can open it too
	BusyTimeout: time.Minute, // how long Update waits for its turn
})
```

### `DB.Update`

`func (db *DB) Update(f func(tx *Tx) error) error`

Runs `f` in a write transaction. If `f` returns an error, nothing is saved. The `Store`s are used inside with `With`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	clients, invoices := clients.With(tx), invoices.With(tx)
	c := Client{Name: "Anna"}
	if err := clients.Insert(&c); err != nil {
		return err // neither of them is saved
	}
	return invoices.Insert(&Invoice{ClientID: c.ID, Total: 1200})
})
```

### `DB.View`

`func (db *DB) View(f func(tx *Tx) error) error`

Runs `f` in a read transaction: everything it reads is from the same moment.

```go
err := db.View(func(tx *goisam.Tx) error {
	n, err := clients.With(tx).By("").Count()
	if err != nil {
		return err
	}
	total, err := goisam.Sum(invoices.With(tx).By(""), func(i *Invoice) int64 { return i.Total })
	fmt.Println(n, total)
	return err
})
```

### `DB.UpdateContext`

`func (db *DB) UpdateContext(ctx context.Context, f func(tx *Tx) error) error`

`Update` that stops when `ctx` ends: while it waits for the turn, while it reads and before the commit. Then it saves nothing and returns `ctx.Err()`.

```go
err := db.UpdateContext(ctx, func(tx *goisam.Tx) error {
	return clients.With(tx).Insert(&Client{Name: "Anna"})
})
if errors.Is(err, context.Canceled) {
	return nil // nothing has been saved
}
```

### `DB.ViewContext`

`func (db *DB) ViewContext(ctx context.Context, f func(tx *Tx) error) error`

`View` whose queries stop when `ctx` ends.

```go
err := db.ViewContext(ctx, func(tx *goisam.Tx) error {
	list, err := invoices.With(tx).By("client").Eq(7).Slice()
	fmt.Println(len(list))
	return err
})
```

### `Tx.Context`

`func (tx *Tx) Context() context.Context`

The context of `UpdateContext` or `ViewContext`, or `context.Background()`.

```go
err := db.UpdateContext(ctx, func(tx *goisam.Tx) error {
	req, err := http.NewRequestWithContext(tx.Context(), "GET", "http://localhost/", nil)
	fmt.Println(req, err)
	return err
})
```

### `DB.Close`

`func (db *DB) Close() error`

Closes the file. It waits for the current `Update` to finish and, with [`SyncEvery`](07-file.md#syncevery), for everything to be on disk.

```go
if err := db.Close(); err != nil {
	return err
}
```

### `DB.Check`

`func (db *DB) Check() error`

Reads the whole file and checks it: checksums, structure and indexes. It does not stop writes.

```go
if err := db.Check(); errors.Is(err, goisam.ErrCorrupt) {
	log.Println("the file is damaged:", err)
}
```

### `DB.CheckContext`

`func (db *DB) CheckContext(ctx context.Context) error`

Like [`DB.Check`](#dbcheck), but it stops with `ctx.Err()` when `ctx` ends.

```go
err := db.CheckContext(ctx)
```

### `DB.Sync`

`func (db *DB) Sync() error`

Waits until everything committed before is on disk. It is only needed with [`SyncEvery`](07-file.md#syncevery): without it, each `Update` already waits. Within an `Update`, it does not include what that one has done.

```go
if err := clients.Insert(&Client{Name: "Anna"}); err != nil {
	return err
}
if err := db.Sync(); err != nil { // now it is on disk
	return err
}
```

### `DB.Stats`

`func (db *DB) Stats() Stats`

Internal counters: pages, free space, cache, version of the format... And [what has been done](07-file.md#logger) since the file was opened: reads, writes, waits.

```go
s := db.Stats()
fmt.Println(s.NumPages*uint64(s.PageSize), "bytes,", s.FreePages, "free pages")
```

### `DB.CopyTo`

`func (db *DB) CopyTo(path string) error`

Copies the database to a new compact file, while it is in use. It never overwrites a file.

```go
err := db.CopyTo("compact.db")
```

### `DB.CopyToContext`

`func (db *DB) CopyToContext(ctx context.Context, path string) error`

Like [`DB.CopyTo`](#dbcopyto), but it stops with `ctx.Err()` when `ctx` ends, and leaves no file.

```go
err := db.CopyToContext(ctx, "compact.db")
```

### `DB.Backup`

`func (db *DB) Backup(dir string, opts *BackupOptions) (string, error)`

Makes a compressed and checked backup in a folder. `opts` can be `nil`.

```go
name, err := db.Backup("backups", nil)
if err != nil {
	return err
}
fmt.Println(name) // backups/data-20261231-235959Z.db.gz
```

### `DB.BackupContext`

`func (db *DB) BackupContext(ctx context.Context, dir string, opts *BackupOptions) (string, error)`

Like [`DB.Backup`](#dbbackup), but it stops with `ctx.Err()` when `ctx` ends, leaves no file and deletes no old backup.

```go
name, err := db.BackupContext(ctx, "backups", nil)
if err != nil {
	return err
}
fmt.Println(name)
```

### `BackupOptions`

`type BackupOptions struct`

Options of `Backup`: `Keep` is how many backups of the database to keep, counting the new one; the oldest are deleted (0 = none).

```go
name, err := db.Backup("backups", &goisam.BackupOptions{Keep: 30})
```

### `Restore`

`func Restore(backup, path string) error`

Creates a database from a backup. It checks it all and never overwrites anything. A backup of the previous version of the format is converted, as `Upgrade` does.

```go
err := goisam.Restore("backups/data-20261231-235959Z.db.gz", "data.db")
```

### `RestoreContext`

`func RestoreContext(ctx context.Context, backup, path string) error`

Like [`Restore`](#restore), but it stops with `ctx.Err()` when `ctx` ends, and leaves no file.

```go
err := goisam.RestoreContext(ctx, "backups/data-20261231-235959Z.db.gz", "data.db")
```

### `RestoreMemory`

`func RestoreMemory(backup string, opts *Options) (*DB, error)`

Opens a backup in memory, without writing any file. It takes and checks the same as `Restore`. What is changed is lost with `Close`, and the backup stays as it was. See [In memory](07-file.md#in-memory).

```go
db, err := goisam.RestoreMemory("backups/data-20261231-235959Z.db.gz", nil)
if err != nil {
	return err
}
defer db.Close() // the backup is not modified
```

### `Upgrade`

`func Upgrade(from, to string) error`

Converts a file of the previous version of the format, which `Open` refuses with `ErrVersion`, into a new file with the current one. It does not touch the old one, and checks the new one before giving it its name.

```go
if _, err := goisam.Open("data.db", nil); errors.Is(err, goisam.ErrVersion) {
	err = goisam.Upgrade("data.db", "data-new.db")
}
```

### `UpgradeContext`

`func UpgradeContext(ctx context.Context, from, to string) error`

Like [`Upgrade`](#upgrade), but it stops with `ctx.Err()` when `ctx` ends, and leaves no file.

```go
err := goisam.UpgradeContext(ctx, "data.db", "data-new.db")
```

### `DB.Dump`

`func (db *DB) Dump(w io.Writer, tables ...string) error`

Writes the tables as JSON, one object per line, while the database is in use. Without names, all of them. The last line says how many tables and records there are, so that `Load` notices if it has been cut. Unlike a backup, it does not depend on the format of the file.

```go
f, err := os.Create("data.json")
if err != nil {
	return err
}
defer f.Close()
err = db.Dump(f)
```

### `Load`

`func Load(path string, r io.Reader) (LoadStats, error)`

Loads what `Dump` writes. If `path` does not exist it creates it; if it exists, it adds the tables and the records. Everything or nothing. A dump that has been cut does not load.

```go
f, err := os.Open("data.json")
if err != nil {
	return err
}
defer f.Close()
st, err := goisam.Load("new.db", f)
```

### `DB.Load`

`func (db *DB) Load(r io.Reader) (LoadStats, error)`

Loads what `Dump` writes into this database, while it is in use. It adds the tables and the records, everything or nothing. Nobody else can write until it ends. If your struct is not exactly that of the dump, load first and call `OpenStore` afterwards.

```go
f, err := os.Open("data.json")
if err != nil {
	return err
}
defer f.Close()
st, err := db.Load(f)
```

### `LoadStats`

`type LoadStats struct`

What `Load` has loaded: tables and records.

```go
st, err := goisam.Load("new.db", os.Stdin)
if err != nil {
	return err
}
fmt.Println(st.Tables, "tables,", st.Records, "records")
```

## Tables with structs

Explained in [Structs and tags](02-structs.md) and [Transactions](05-transactions.md).

### `OpenStore`

`func OpenStore[T any](db *DB, name string) (*Store[T], error)`

Opens a table to keep `T` structs, and creates it or adapts it to `T`. With [`MustExist`](07-file.md#mustexist) it does not create it: `ErrNoTable`. The tags are in [Structs and tags](02-structs.md).

```go
clients, err := goisam.OpenStore[Client](db, "clients")
if err != nil {
	return err
}
```

### `OpenAll`

`func OpenAll[T any](db *DB) (*T, error)`

Opens all the tables of a struct that embeds `Tables`, in a single transaction. With [`MustExist`](07-file.md#mustexist), if any is missing, `ErrNoTable`. It also fills in the [`Query` fields](05-transactions.md#a-field-for-each-index), one for each index.

```go
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients"`
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`
}

shop, err := goisam.OpenAll[Shop](db)
if err != nil {
	return err
}
err = shop.Clients.Insert(&Client{Name: "Anna"})
```

### `Tables.Update`

`func (g *Tables[T]) Update(f func(*T) error) error`

Like `DB.Update`, but `f` receives the tables already in the transaction. Within another transaction it carries on in it.

```go
err := shop.Update(func(s *Shop) error {
	c := Client{Name: "Anna"}
	if err := s.Clients.Insert(&c); err != nil {
		return err
	}
	return s.Invoices.Insert(&Invoice{ClientID: c.ID})
})
```

### `Tables.View`

`func (g *Tables[T]) View(f func(*T) error) error`

Like `DB.View`, with the tables already in the transaction.

```go
err := shop.View(func(s *Shop) error {
	n, err := s.Invoices.By("client").Eq(7).Count()
	fmt.Println(n)
	return err
})
```

### `Tables.UpdateContext`

`func (g *Tables[T]) UpdateContext(ctx context.Context, f func(*T) error) error`

`Tables.Update` with a context, like `DB.UpdateContext`.

```go
err := shop.UpdateContext(ctx, func(s *Shop) error {
	return s.Clients.Insert(&Client{Name: "Anna"})
})
```

### `Tables.ViewContext`

`func (g *Tables[T]) ViewContext(ctx context.Context, f func(*T) error) error`

`Tables.View` with a context, like `DB.ViewContext`.

```go
err := shop.ViewContext(ctx, func(s *Shop) error {
	n, err := s.Clients.By("").Count()
	fmt.Println(n)
	return err
})
```

### `Tables.With`

`func (g *Tables[T]) With(tx *Tx) *T`

The tables bound to a transaction that is already open.

```go
err := db.Update(func(tx *goisam.Tx) error {
	s := shop.With(tx)
	return s.Clients.Delete(7)
})
```

### `Store.With`

`func (s *Store[T]) With(tx *Tx) *Store[T]`

The same table bound to a transaction. Inside an `Update`, without it you get `ErrNeedWith`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	return clients.With(tx).Modify(func(c *Client) { c.Zone = 2 }, 7)
})
```

### `Validator`

`type Validator interface{ Validate() error }`

If the struct has this method, it is called before saving each record. Its error is also `ErrInvalid`.

```go
type Product struct {
	Code  string `goisam:"code,key"`
	Price int64  `goisam:"price"`
}

func (p *Product) Validate() error {
	p.Code = strings.TrimSpace(p.Code) // it can also fix the record
	if p.Price < 0 {
		return errors.New("the price cannot be negative")
	}
	return nil
}
```

## Records

Explained in [Saving and reading records](03-records.md).

### `Store.Insert`

`func (s *Store[T]) Insert(recs ...*T) error`

Adds records, all of them or none. It fills in the `serial` fields.

```go
anna, biel := Client{Name: "Anna"}, Client{Name: "Biel"}
if err := clients.Insert(&anna, &biel); errors.Is(err, goisam.ErrDuplicate) {
	return err
}
fmt.Println(anna.ID, biel.ID) // the numbers they have been given
```

### `Store.Get`

`func (s *Store[T]) Get(key ...any) (T, error)`

The record with this primary key, or `ErrNotFound`.

```go
c, err := clients.Get(7)
if errors.Is(err, goisam.ErrNotFound) {
	fmt.Println("there is no client 7")
}
l, err := lines.Get(invoiceID, 1) // a key of two fields
```

### `Store.Exists`

`func (s *Store[T]) Exists(key ...any) (bool, error)`

Whether there is a record with this primary key, without reading it.

```go
ok, err := clients.Exists(7)
```

### `Store.Update`

`func (s *Store[T]) Update(recs ...*T) error`

Replaces the records that have the same primary key, or returns `ErrNotFound`.

```go
c, err := clients.Get(7)
if err != nil {
	return err
}
c.City = "Vic"
err = clients.Update(&c)
```

### `Store.Modify`

`func (s *Store[T]) Modify(f func(*T), key ...any) error`

Reads a record, changes it with `f` and saves it, without anybody being able to change it in between.

```go
err := clients.Modify(func(c *Client) { c.Age++ }, 7)
```

### `Store.Upsert`

`func (s *Store[T]) Upsert(recs ...*T) error`

Replaces the records that are already there and inserts the others.

```go
err := clients.Upsert(&Client{ID: 7, Name: "Anna"})
```

### `Store.Delete`

`func (s *Store[T]) Delete(key ...any) error`

Deletes the record with this primary key. With references it can give `ErrInUse`, or delete others in cascade.

```go
err := clients.Delete(7)
if errors.Is(err, goisam.ErrInUse) {
	fmt.Println("client 7 has invoices")
}
```

### `Store.Clear`

`func (s *Store[T]) Clear() error`

Deletes all the records at once, without reading them, so it needs no memory. The indexes and the numbering stay. If records of another table refer to them, `ErrInUse`.

```go
err := lines.Clear()
```

## Queries

Explained in [Queries](04-queries.md). A `Query` reads nothing until `All`, `Slice`, `First` or `Count` is called, and its methods return a copy.

### `Store.All`

`func (s *Store[T]) All() iter.Seq2[T, error]`

Walks all the records in primary key order.

```go
for c, err := range clients.All() {
	if err != nil {
		return err
	}
	fmt.Println(c.Name)
}
```

### `Store.By`

`func (s *Store[T]) By(index string) Query[T]`

Starts a query in the order of an index. `""` is the primary key.

```go
q := clients.By("city").Eq("Girona")
```

### `Store.Where`

`func (s *Store[T]) Where(f func(*T) bool) Query[T]`

Starts a query with the records that satisfy `f`. It reads them all: see `Query.Where`.

```go
young, err := clients.Where(func(c *Client) bool { return c.Age < 30 }).Slice()
```

### `Store.OrderBy`

`func (s *Store[T]) OrderBy(cmps ...func(a, b *T) int) Query[T]`

Starts a query with all the records, sorted in memory.

```go
oldest, err := clients.OrderBy(goisam.Desc(func(c *Client) int { return c.Age })).Limit(10).Slice()
```

### `Query.Eq`

`func (q Query[T]) Eq(vals ...any) Query[T]`

The records with these values in the first fields of the index.

```go
q := clients.By("city_name").Eq("Girona", "Anna")
noTaxID := clients.By("taxid").Eq(nil) // the nil ones
```

### `Query.Prefix`

`func (q Query[T]) Prefix(vals ...any) Query[T]`

The records with a string that begins like the last value. The others must be equal, as in `Eq`.

```go
q := clients.By("city_name").Prefix("Girona", "An")
```

### `Query.From`

`func (q Query[T]) From(vals ...any) Query[T]`

From these values on, inclusive.

```go
q := invoices.By("").From(100) // 100 and the following ones
```

### `Query.To`

`func (q Query[T]) To(vals ...any) Query[T]`

Up to these values, inclusive.

```go
q := invoices.By("").To(100) // up to 100
```

### `Query.After`

`func (q Query[T]) After(vals ...any) Query[T]`

After these values, without them.

```go
q := invoices.By("").After(100) // from 101 on
```

### `Query.Before`

`func (q Query[T]) Before(vals ...any) Query[T]`

Before these values, without them.

```go
q := invoices.By("").Before(100) // up to 99
```

### `Query.AfterRecord`

`func (q Query[T]) AfterRecord(rec *T) Query[T]`

The records that come after `rec` in the order of the query. It is for [pagination](09-recipes.md); `nil` is the first page.

```go
var last *Invoice // the last one of the previous page
page, err := invoices.By("").Reverse().AfterRecord(last).Limit(20).Slice()
```

### `Query.Where`

`func (q Query[T]) Where(f func(*T) bool) Query[T]`

Among the records of the query, those that satisfy `f`. It reads them all: narrow them down first with an index.

```go
q := clients.By("city").Eq("Vic").Where(func(c *Client) bool { return !c.Inactive })
```

### `Query.OrderBy`

`func (q Query[T]) OrderBy(cmps ...func(a, b *T) int) Query[T]`

Sorts the records in memory. Each function breaks the ties of the previous one.

```go
q := clients.By("city").Eq("Vic").OrderBy(
	goisam.Desc(func(c *Client) int { return c.Age }),
	goisam.Asc(func(c *Client) string { return c.Name }))
```

### `Asc`

`func Asc[T any, K cmp.Ordered](key func(*T) K) func(a, b *T) int`

A comparison for `OrderBy`, from smallest to largest.

```go
byName := goisam.Asc(func(c *Client) string { return c.Name })
q := clients.OrderBy(byName)
```

### `Desc`

`func Desc[T any, K cmp.Ordered](key func(*T) K) func(a, b *T) int`

A comparison for `OrderBy`, from largest to smallest.

```go
q := invoices.OrderBy(goisam.Desc(func(i *Invoice) int64 { return i.Total }))
```

### `Fold`

`func Fold(s string) string`

Lower case and without accents, as `text` indexes do. Useful in `Where` and `OrderBy`.

```go
q := clients.OrderBy(goisam.Asc(func(c *Client) string { return goisam.Fold(c.Name) }))
fmt.Println(goisam.Fold("Àngels")) // angels
```

### `Query.Reverse`

`func (q Query[T]) Reverse() Query[T]`

Reverses the order of the results.

```go
latest, err := invoices.By("").Reverse().Limit(10).Slice()
```

### `Query.Limit`

`func (q Query[T]) Limit(n int) Query[T]`

At most `n` records, the first ones after filtering and sorting.

```go
first10, err := clients.By("city").Eq("Vic").Limit(10).Slice()
```

### `Query.WithContext`

`func (q Query[T]) WithContext(ctx context.Context) Query[T]`

Makes the query stop, with `ctx.Err()`, when `ctx` ends.

```go
list, err := clients.By("city").Eq("Vic").WithContext(ctx).Slice()
```

### `Query.All`

`func (q Query[T]) All() iter.Seq2[T, error]`

Walks the records of the query. If there is an error, it comes in the last iteration.

```go
for c, err := range clients.By("city").Eq("Girona").All() {
	if err != nil {
		return err
	}
	fmt.Println(c.Name)
}
```

### `Query.Slice`

`func (q Query[T]) Slice() ([]T, error)`

All the records of the query, in a slice.

```go
list, err := clients.By("city").Eq("Girona").Slice()
```

### `Query.First`

`func (q Query[T]) First() (T, error)`

The first record of the query, or `ErrNotFound`.

```go
newest, err := clients.By("since").First()
```

### `Query.Count`

`func (q Query[T]) Count() (int, error)`

How many records the query has. Without `Where`, it does not read them.

```go
n, err := clients.By("city").Eq("Vic").Count()
```

### `Query.Keys`

`func (q Query[T]) Keys() iter.Seq2[[]any, error]`

The values of the index followed by those of the primary key, without reading the records, which is faster. Not with `Where` or `OrderBy`.

```go
for k, err := range clients.By("city").Eq("Vic").Keys() {
	if err != nil {
		return err
	}
	fmt.Println(k[0], k[1]) // the city and the ID
}
```

### `Query.Explain`

`func (q Query[T]) Explain() (Plan, error)`

Runs the query and tells how many records it has read and returned. If it reads many more, an index is missing.

```go
plan, err := clients.Where(func(c *Client) bool { return c.City == "Vic" }).Explain()
fmt.Println(plan) // clients by primary key: 20000 read, 36 returned, 7.011ms
```

### `Plan.String`

`func (p Plan) String() string`

The result of `Explain` in one line. The fields `Read`, `Returned`, `Sorted` and `Time` give it in parts.

```go
plan, err := clients.By("city").Eq("Vic").Explain()
if err != nil {
	return err
}
fmt.Println(plan.String()) // clients by city: 36 read, 36 returned, 85µs
if plan.Read > 10*plan.Returned {
	log.Println("an index is missing:", plan)
}
```

### `Query.Update`

`func (q Query[T]) Update(f func(*T)) (int, error)`

Changes all the records of the query with `f`, in one transaction. It returns how many.

```go
n, err := clients.By("city").Eq("Girona").Update(func(c *Client) { c.Zone = 17 })
```

### `Query.Delete`

`func (q Query[T]) Delete() (int, error)`

Deletes all the records of the query, or none. It returns how many.

```go
n, err := clients.Where(func(c *Client) bool { return c.Inactive }).Delete()
```

## Totals

Explained in [Adding up and grouping](04-queries.md#adding-up-and-grouping).

### `Sum`

`func Sum[T any, V Number](q Query[T], value func(*T) V) (V, error)`

Adds up a value of each record. If it does not fit in the type, `ErrSumOverflow`.

```go
total, err := goisam.Sum(invoices.By("client").Eq(7), func(i *Invoice) int64 { return i.Total })
```

### `Summarize`

`func Summarize[T any, V Number](q Query[T], value func(*T) V) (Summary[V], error)`

Like `Sum`, and also how many there are, the smallest, the largest and the average (`Mean`).

```go
s, err := goisam.Summarize(invoices.By(""), func(i *Invoice) int64 { return i.Total })
fmt.Println(s.Count, s.Sum, s.Min, s.Max, s.Mean())
```

### `Summary.Mean`

`func (s Summary[V]) Mean() float64`

The average of a `Summary`, or 0 if there are no records.

```go
s, err := goisam.Summarize(invoices.By("client").Eq(7), func(i *Invoice) int64 { return i.Total })
fmt.Printf("%.2f\n", s.Mean())
```

### `GroupBy`

`func GroupBy[T any, K comparable, V Number](q Query[T], key func(*T) K, value func(*T) V) ([]Group[K, V], error)`

A `Summary` for each value of `key`. Only the summaries are kept in memory.

```go
perClient, err := goisam.GroupBy(invoices.By("client"),
	func(i *Invoice) int64 { return i.ClientID },
	func(i *Invoice) int64 { return i.Total })
for _, g := range perClient {
	fmt.Println(g.Key, g.Count, g.Sum)
}
```

### `CountBy`

`func CountBy[T any, K comparable](q Query[T], key func(*T) K) ([]KeyCount[K], error)`

How many records there are for each value of `key`.

```go
perCity, err := goisam.CountBy(clients.By("city"), func(c *Client) string { return c.City })
for _, k := range perCity {
	fmt.Println(k.Key, k.Count)
}
```

## Relations

Explained in [Relating tables](06-relations.md). The field needs a `ref` to the other table.

### `Join`

`func Join[L, R any](q Query[L], ref string, to *Store[R]) iter.Seq2[Pair[L, *R], error]`

Each record of the query with the one that its field `ref` refers to. `Right` is `nil` only if the field is.

```go
for p, err := range goisam.Join(invoices.By("").Limit(20), "client", clients) {
	if err != nil {
		return err
	}
	fmt.Println(p.Left.ID, p.Right.Name)
}
```

### `JoinMany`

`func JoinMany[L, R any](q Query[L], from *Store[R], ref string) iter.Seq2[Pair[L, []R], error]`

Each record of the query with all those of `from` that refer to it.

```go
for p, err := range goisam.JoinMany(clients.By("city").Eq("Girona"), invoices, "client") {
	if err != nil {
		return err
	}
	fmt.Println(p.Left.Name, len(p.Right))
}
```

## Tables without structs

Explained in [Tables without structs](10-dynamic-tables.md). A record is a `[]any` with one value per field, in order. They are used within `db.Update` or `db.View`, with `tx`.

### `Tx.CreateTable`

`func (tx *Tx) CreateTable(d Def) (*Table, error)`

Creates an empty table from a `Def`, with its `Field`s, `Key` and `Index`es.

```go
err := db.Update(func(tx *goisam.Tx) error {
	_, err := tx.CreateTable(goisam.Def{
		Name: "readings",
		Fields: []goisam.Field{
			{Name: "id", Kind: goisam.Int64, Serial: true},
			{Name: "sensor", Kind: goisam.String},
			{Name: "degrees", Kind: goisam.Float64, Nullable: true},
		},
		Key:     []goisam.KeyField{{Name: "id"}},
		Indexes: []goisam.Index{{Name: "sensor", Fields: []goisam.KeyField{{Name: "sensor"}}}},
	})
	return err
})
```

### `Tx.Table`

`func (tx *Tx) Table(name string) (*Table, error)`

Opens a table, or returns `ErrNoTable`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	fmt.Println(t.Columns())
	return nil
})
```

### `Tx.Tables`

`func (tx *Tx) Tables() ([]string, error)`

The names of all the tables, sorted.

```go
err := db.Update(func(tx *goisam.Tx) error {
	names, err := tx.Tables()
	fmt.Println(names)
	return err
})
```

### `Tx.DropTable`

`func (tx *Tx) DropTable(name string) error`

Drops a table with all its data. If another one refers to it, `ErrInUse`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	return tx.DropTable("readings")
})
```

### `Tx.RenameTable`

`func (tx *Tx) RenameTable(old, name string) error`

Changes the name of a table without touching its data. The `ref` of the tables that refer to it change too.

```go
err := db.Update(func(tx *goisam.Tx) error {
	return tx.RenameTable("readings", "measures")
})
```

### `MaxName`

`const MaxName = 64`

The maximum length, in bytes, of the name of a table, a field or an index: 64. A longer one gives `ErrSchema`.

```go
name := "readings"
if len(name) > goisam.MaxName {
	return errors.New("the name is too long")
}
```

### `Table.Insert`

`func (t *Table) Insert(row ...any) error`

Adds a record. A `nil` in the `Serial` field takes the next number.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Insert(nil, "kitchen", 21.5)
})
```

### `Table.InsertSerial`

`func (t *Table) InsertSerial(row ...any) (int64, error)`

Like `Insert`, and returns the number that the `Serial` field has got.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	id, err := t.InsertSerial(nil, "kitchen", 21.5)
	fmt.Println(id)
	return err
})
```

### `Table.Get`

`func (t *Table) Get(pk ...any) ([]any, error)`

The record with this primary key, or `ErrNotFound`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	row, err := t.Get(int64(1))
	fmt.Println(row...)
	return err
})
```

### `Table.Update`

`func (t *Table) Update(row ...any) error`

Replaces the record with the same primary key, or returns `ErrNotFound`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Update(int64(1), "kitchen", 22.0)
})
```

### `Table.Upsert`

`func (t *Table) Upsert(row ...any) error`

Inserts the record or replaces the one with the same primary key.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Upsert(int64(1), "kitchen", 22.0)
})
```

### `Table.Delete`

`func (t *Table) Delete(pk ...any) error`

Deletes the record with this primary key, or returns `ErrNotFound`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Delete(int64(1))
})
```

### `Table.DeleteAll`

`func (t *Table) DeleteAll(pks ...[]any) error`

Deletes several records at once, or none. They can refer to each other.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DeleteAll([]any{int64(1)}, []any{int64(2)})
})
```

### `Table.Clear`

`func (t *Table) Clear() error`

Deletes all the records at once, without reading them. If records of another table refer to them, `ErrInUse`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Clear()
})
```

### `Table.Columns`

`func (t *Table) Columns() []string`

The names of the fields, in the order of the records.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	fmt.Println(t.Columns()) // [id sensor degrees]
	return nil
})
```

### `Table.Def`

`func (t *Table) Def() (Def, error)`

The whole definition: fields, key and indexes.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	d, err := t.Def()
	for _, ix := range d.Indexes {
		fmt.Println(ix.Name, ix.Unique)
	}
	return err
})
```

### `Table.AddField`

`func (t *Table) AddField(f Field) error`

Adds a field at the end, without rewriting any record. If it is not `Nullable`, it needs a `Default`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AddField(goisam.Field{Name: "valid", Kind: goisam.Bool, Default: true})
})
```

### `Table.DropField`

`func (t *Table) DropField(name string) error`

Removes a field that is not in any key. The fields after it change position.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DropField("valid")
})
```

### `Table.RenameField`

`func (t *Table) RenameField(old, name string) error`

Changes the name of a field without touching the data.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.RenameField("degrees", "celsius")
})
```

### `Table.AddIndex`

`func (t *Table) AddIndex(d Index) error`

Creates an index and fills it. In a `Unique` one with repeated values, `ErrDuplicate`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AddIndex(goisam.Index{Name: "degrees", Fields: []goisam.KeyField{{Name: "degrees", Desc: true}}})
})
```

### `Table.DropIndex`

`func (t *Table) DropIndex(name string) error`

Drops an index.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DropIndex("degrees")
})
```

### `Table.RenameIndex`

`func (t *Table) RenameIndex(old, name string) error`

Changes the name of an index, without rebuilding it.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.RenameIndex("sensor", "by_sensor")
})
```

### `Table.AddRef`

`func (t *Table) AddRef(field, target string, cascade bool) error`

Makes a field have to hold the primary key of a record of `target`. If some record does not, `ErrNoRef`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AddRef("sensor", "sensors", false)
})
```

### `Table.DropRef`

`func (t *Table) DropRef(field string) error`

Removes the reference of a field. The values do not change.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DropRef("sensor")
})
```

### `Table.SetTime`

`func (t *Table) SetTime(field string, isTime bool) error`

Tells whether an `Int64` field is a date, in microseconds since 1970. The values do not change: it is for
whoever shows them. `Store` does it by itself with the `time.Time` fields.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("events")
	if err != nil {
		return err
	}
	return t.SetTime("at", true)
})
```

### `Table.LastSerial`

`func (t *Table) LastSerial() int64`

The last number of the `Serial` field, or 0.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	fmt.Println(t.LastSerial())
	return nil
})
```

### `Table.AdvanceSerial`

`func (t *Table) AdvanceSerial(n int64) error`

Makes the numbering go on after `n`. It never goes back.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AdvanceSerial(1000) // the next one will be 1001
})
```

### `Table.Cursor`

`func (t *Table) Cursor(index string) (*Cursor, error)`

A cursor on an index (`""` = primary key), without a position. See [Cursors](#cursors).

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
		row, err := c.Row()
		if err != nil {
			return err
		}
		fmt.Println(row...)
	}
	return c.Err()
})
```

## Cursors

A `Cursor` walks a table in the order of an index. The methods that move it return `false` if there is no record there, either because it is the end or because of an error: after the loop, check `Err`. In the examples, `c` comes from `t.Cursor("sensor")`, as in [`Table.Cursor`](#tablecursor).

### `Cursor.First`

`func (c *Cursor) First() bool`

Goes to the first record.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
		// all of them, from the first one
	}
	return c.Err()
})
```

### `Cursor.Last`

`func (c *Cursor) Last() bool`

Goes to the last record.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Last(); ok; ok = c.Prev() {
		// all of them, backwards
	}
	return c.Err()
})
```

### `Cursor.Next`

`func (c *Cursor) Next() bool`

Moves to the next record.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.First() && c.Next() {
		row, err := c.Row() // the second one
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.Prev`

`func (c *Cursor) Prev() bool`

Moves to the previous record.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.Last() && c.Prev() {
		row, err := c.Row() // the second to last
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.Seek`

`func (c *Cursor) Seek(vals ...any) bool`

Goes to the first record that matches `vals` or comes after it.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Seek("kitchen"); ok && c.Matches("kitchen"); ok = c.Next() {
		// those of the kitchen
	}
	return c.Err()
})
```

### `Cursor.SeekGT`

`func (c *Cursor) SeekGT(vals ...any) bool`

Goes to the first record after all those that match `vals`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.SeekGT("kitchen") {
		row, err := c.Row() // the first sensor after the kitchen
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.SeekLE`

`func (c *Cursor) SeekLE(vals ...any) bool`

Goes to the last record that matches `vals` or comes before it.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.SeekLE("kitchen"); ok; ok = c.Prev() {
		// the kitchen and those before, backwards
	}
	return c.Err()
})
```

### `Cursor.SeekLT`

`func (c *Cursor) SeekLT(vals ...any) bool`

Goes to the last record before all those that match `vals`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.SeekLT("kitchen") {
		row, err := c.Row() // the last sensor before the kitchen
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.Valid`

`func (c *Cursor) Valid() bool`

Whether the cursor is on a record.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	c.Seek("kitchen")
	fmt.Println(c.Valid())
	return c.Err()
})
```

### `Cursor.Row`

`func (c *Cursor) Row() ([]any, error)`

Reads the current record.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.First() {
		row, err := c.Row()
		if err != nil {
			return err
		}
		fmt.Println(row...)
	}
	return c.Err()
})
```

### `Cursor.Key`

`func (c *Cursor) Key() ([]any, error)`

The values of the current key without reading the record, which is faster. In an index, the indexed fields and then the primary key.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
		key, err := c.Key()
		if err != nil {
			return err
		}
		fmt.Println(key...) // sensor and id
	}
	return c.Err()
})
```

### `Cursor.Matches`

`func (c *Cursor) Matches(vals ...any) bool`

Whether the first fields of the current key are exactly `vals`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Seek("kitchen"); ok && c.Matches("kitchen"); ok = c.Next() {
	}
	return c.Err()
})
```

### `Cursor.Compare`

`func (c *Cursor) Compare(vals ...any) (int, error)`

Compares the current key with `vals`: negative if it comes before, 0 if it matches and positive if it comes after.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Seek("b"); ok; ok = c.Next() {
		if d, err := c.Compare("m"); err != nil || d > 0 {
			return err // from "b" to "m"
		}
	}
	return c.Err()
})
```

### `Cursor.Err`

`func (c *Cursor) Err() error`

The error of the last operation. Reaching the end is not an error.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
	}
	if err := c.Err(); err != nil {
		return err
	}
	return nil
})
```

### `Prefix`

`type Prefix string`

The beginning of a string, to search with a cursor.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	p := goisam.Prefix("kit")
	for ok := c.Seek(p); ok && c.Matches(p); ok = c.Next() {
		// the sensors that begin with "kit"
	}
	return c.Err()
})
```

## Errors

All the errors, with what they mean, are in [Errors and limits](08-errors.md). They are checked with `errors.Is`.

### `ConflictError`

`type ConflictError struct`

With `ErrDuplicate`, `ErrNoRef` and `ErrInUse`, which table and which fields have caused it.

```go
err := clients.Delete(7)
var c *goisam.ConflictError
if errors.As(err, &c) {
	fmt.Println(c.Table, c.Fields, c.Ref) // invoices [client] clients
}
```

Back to [the guide](README.md).
