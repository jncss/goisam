# goisam

**English** · [Català](README.ca.md) · [Español](README.es.md)

An embedded database for Go: tables with indexes and transactions in a single file,
without a server or dependencies. Tables are defined with Go structs and tags.

```go
type Client struct {
	ID    int64   `goisam:"id,key,serial"`
	Name  string  `goisam:"name"`
	City  string  `goisam:"city,index"`
	TaxID *string `goisam:"taxid,unique"` // a pointer allows nil
}

db, err := goisam.Open("data.db", nil)
defer db.Close()

clients, err := goisam.OpenStore[Client](db, "clients") // creates the table, or adapts it

anna := Client{Name: "Anna", City: "Girona"}
err = clients.Insert(&anna) // anna.ID now has the assigned number

c, err := clients.Get(anna.ID)
c.City = "Vic"
err = clients.Update(&c)

for c, err := range clients.By("city").Eq("Girona").All() {
	fmt.Println(c.Name, err)
}

n, err := clients.Where(func(c *Client) bool { return c.TaxID == nil }).Delete()
```

## What it offers

- **Structs with tags**: composite keys, automatic numbering, indexes, unique values,
  `nil`, JSON and [references](docs/en/06-relations.md#references) between tables. If you
  change the struct, the table adapts itself.
- **Tables read together** with
  [`Join` and `JoinMany`](docs/en/06-relations.md#reading-two-tables-together).
- **Validation**: a `Validate` method in the struct decides what can be saved.
- **Queries** by index, by range, with filters and in any order, and
  [sums by group](docs/en/04-queries.md#adding-up-and-grouping).
  [Text indexes](docs/en/02-structs.md#text-indexes) ignore case and accents.
- **Transactions**: all or nothing, and readers never wait for writers.
  [`OpenAll`](docs/en/05-transactions.md#without-with-openall) puts all the tables
  together in them, with [a field for each index](docs/en/05-transactions.md#a-field-for-each-index)
  if you want the compiler to check their names.
- **Survives crashes**: if the program dies or the power goes out, everything that was
  committed is there. It is tested with a power cut simulator.
- **Several processes** at once on the same file.
- **[In memory](docs/en/07-file.md#in-memory)** too, without a file, for tests and temporary data.
- **Backups**, compressed and checked, while the database is in use.
- **Tells what goes slowly**: with a [`Logger`](docs/en/07-file.md#logger), which line of your program
  made each slow transaction, and whether it waited, ran or was saving.

## When to choose something else

- **You need SQL**, or programs in other languages have to open the file: use SQLite, which also
  works [without cgo](https://pkg.go.dev/modernc.org/sqlite).
- **Many small writes per second from a single goroutine, each one safe on disk before going on.** SQLite
  is faster at that. On our machine, with one record per transaction:
  - Waiting for the disk each time: goisam does from 130 to 150 per second, and SQLite
    (`synchronous=FULL`) from 250 to 420. But if 8 goroutines write at once, goisam does 470, because
    [they share the wait](docs/en/05-transactions.md#goroutines), and SQLite about 200. Here
    are [all the figures](compare/README.md).
  - Without waiting: goisam, with [`SyncEvery`](docs/en/07-file.md#syncevery), does from 16,000 to
    20,000, and SQLite (`synchronous=NORMAL`) about the same. In exchange, the last ones can be lost: in
    both if the power goes out, and in goisam also if the program dies.

  If you can group them, 100 in each transaction, goisam does 12,000 per second waiting for the disk.
- **Several machines** have to use the same data. goisam has no server and no replication, and does
  not work on network drives: use PostgreSQL, for example.
- **The file has to be encrypted.** goisam does not do it: encrypt the disk, or the fields from
  your program.

## Documentation

**[The guide](docs/en/README.md)** explains everything with examples. To get started:
[First steps](docs/en/01-first-steps.md). To find a specific function, the
[reference](docs/en/12-reference.md) has them all, with an example of each one.

To modify goisam itself, [DESIGN.md](DESIGN.md) explains how it works inside.

In [examples/shop](examples/shop/README.md) there is a whole program: a web for clients
and invoices.

## Installing it

```
go get github.com/jncss/goisam
```

Go 1.26 or later is required: goisam supports the last two versions of Go, as Go itself does.

There is also a [tool](docs/en/07-file.md#the-goisam-tool) to
view the data, to check, export, import, compact, back up, recover and upgrade files, to drop and rename tables, and to write their Go structs:

```
go install github.com/jncss/goisam/cmd/goisam@latest
```

**Version 0.19.** The API is the one planned for 1.0, but until then it and the file format
can still change, if using it shows a problem. Each change is explained in the
[releases](https://github.com/jncss/goisam/releases).

## License

[MIT](LICENSE)
