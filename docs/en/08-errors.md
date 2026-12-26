# 8. Errors and limits

**English** · [Català](../ca/08-errors.md) · [Español](../es/08-errors.md)

Errors are checked with `errors.Is`, never with `==`, because they usually carry more
details:

```go
_, err := clients.Get(7)
switch {
case err == nil:
	// it is there
case errors.Is(err, goisam.ErrNotFound):
	// it is not there
default:
	return err
}
```

## The everyday ones

| Error | Meaning |
|---|---|
| `ErrNotFound` | There is no record with that key, or `First` found nothing |
| `ErrDuplicate` | The primary key or a `unique` value is already there |
| `ErrNoRef` | A [`ref`](06-relations.md#references) field names a record that does not exist |
| `ErrInUse` | It cannot be deleted: other records refer to it without [`cascade`](06-relations.md#deleting-in-cascade) |
| `ErrInvalid` | The [`Validate`](03-records.md#validating-before-saving) of the record returned an error |
| `ErrBusy` | It waited too long to write |
| `ErrLocked` | Another process has the file open |

If you get `ErrBusy`, there is some very long `Update`. If it always comes up in the same
place, maybe an `Update` is waiting for another goroutine that also wants to write.

### Knowing what failed

`ErrDuplicate`, `ErrNoRef` and `ErrInUse` carry a `*goisam.ConflictError`, which is obtained
with `errors.As`:

```go
err := invoices.Insert(&Invoice{ClientID: 99})
var c *goisam.ConflictError
if errors.As(err, &c) {
	fmt.Println(c.Err, c.Table, c.Fields, c.Values)
}
```

| Field | `ErrDuplicate` | `ErrNoRef` and `ErrInUse` |
|---|---|---|
| `Table` | The table being saved to | The table that has the `ref` field |
| `Fields` | The repeated fields | The `ref` field |
| `Values` | The repeated values | The key that does not exist, or that is still in use |
| `Index` | The index, or `""` if it is the primary key | `""` |
| `Ref` | `""` | The other table |

The names are those of the tags, not the Go ones. If a client cannot be deleted because it has
invoices, for example, `Table` is `invoices`, `Fields` is `[client]` and `Ref` is `clients`.

The text of the error also carries the values. Keep it in mind if you save it to a log and they
are personal data.

## Program errors

They come up right away, the first time that code runs:

| Error | Meaning |
|---|---|
| `ErrSchema` | A tag is malformed, the struct does not match the existing table, or the field given to `Join` has no `ref` to the other one |
| `ErrNeedWith` | Within an `Update` a [`With(tx)`](05-transactions.md#always-use-with) is missing, or the `tx` belongs to another file, or the two tables of a `Join` are not in the same one, or `Update` or `Close` were called inside it. Trying again will not help |
| `ErrNoIndex` | `By`, or the [tag of a query](05-transactions.md#a-field-for-each-index) of `OpenAll`, with an index that does not exist |
| `ErrKeyType` | Searching for a value of a type that is not that of the field |
| `ErrBadRow` | The record cannot be saved, or `Modify` or `Query.Update` changed its primary key |
| `ErrSumOverflow` | The result of `Sum` or `GroupBy` does not fit in the type of the values |
| `ErrReadOnly` | Trying to write within a `View`, or with a file opened with `ReadOnly` |
| `ErrTxDone`, `ErrClosed` | Using a finished transaction or a closed database |
| `ErrNoShared` | `Options.Shared` is not available on this system |
| `ErrNoTable` | The table does not exist: `OpenStore` or `OpenAll` with [`MustExist`](07-file.md#mustexist), or `tx.Table` |
| `ErrTableExists`, `ErrIndexExists`, `ErrNoSerial` | Only with [tables without structs](10-dynamic-tables.md) |

## Limits

| Limit | Value | Error |
|---|---|---|
| A record | 16 MB | `ErrValueTooLarge` |
| A primary key, or the fields of an index plus the primary key | 1024 bytes | `ErrKeyTooLarge` |
| The name of a table, field or index | 64 bytes | `ErrSchema` |
| The largest `serial` | 9,223,372,036,854,775,807 | `ErrSerialFull` |

The one on keys is the one you can run into by accident: if you put an index on a text field,
limit its length before saving it. With pages smaller than 4096 bytes, the limit is a quarter of a
page. Searching for a longer string is not an error: it is just not found.

## Disk problems

| Error | Meaning | What to do |
|---|---|---|
| `ErrFailed` | The disk failed right at the commit | Close and open again |
| `ErrCorrupt` | The file is damaged | Restore a backup |
| `ErrVersion` | The file is fine, but it has [another version of the format](11-file-format.md#versions-of-the-format) | Update goisam; if it is older, `Upgrade` |
| `ErrTxBroken` | An operation failed halfway within a transaction | The transaction is discarded automatically |

When the disk fails in the middle of a commit, there is no way to know whether the changes were
saved. When you open the file again you will find all those of that transaction or none, and all the
previous ones. With [`SyncEvery`](07-file.md#syncevery), the last ones before it can be missing too:
those that had not reached the disk yet.

If the disk is full, `Update` gives the error of the system and changes nothing: the file goes back to
its previous size and you can go on. Deleting records also needs some space, because nothing is ever
modified in place until the change is committed.

Each page of the file carries a check code. If the disk returns wrong data, you will get `ErrCorrupt`
instead of false data. If there is no backup, [`goisam recover`](07-file.md#recovering-a-damaged-file) saves what can be
read of a damaged file.

Next: [Recipes](09-recipes.md).
