# 5. Transactions

**English** · [Català](../ca/05-transactions.md) · [Español](../es/05-transactions.md)

A transaction groups operations so that all of them are done or none is, and so that
nobody sees a half-done state.

Each method of a `Store` is already a transaction. You only need to think about it when
you want to put several together.

## Writing: `Update`

```go
err := db.Update(func(tx *goisam.Tx) error {
	clients := clients.With(tx)
	invoices := invoices.With(tx)

	c, err := clients.Get(7)
	if err != nil {
		return err
	}
	c.Zone++
	if err := clients.Update(&c); err != nil {
		return err
	}
	return invoices.Insert(&Invoice{ClientID: c.ID, Date: time.Now()})
})
```

- If the function returns `nil`, everything is saved.
- If it returns an error, or panics, nothing is saved, and `db.Update` returns that
  error.

## Always use `With`

`clients.With(tx)` is the same table, but within the transaction. This should always be
the first line of the function, with the same variable name: that way the other one is
hidden and you cannot get it wrong.

If you forget it, the operation returns `ErrNeedWith` right away, whether it writes or
reads. It is only undetected if you do it from another goroutine: then writing waits for
30 seconds and gives `ErrBusy`, and reading does not see the changes that the
transaction has not saved yet.

The same happens if you call a function of yours that uses the outer `Store`. The best
thing is for it to take the `Store` as a parameter:

```go
func deactivate(clients *goisam.Store[Client], id int64) error {
	c, err := clients.Get(id)
	if err != nil {
		return err
	}
	c.Inactive = true
	return clients.Update(&c)
}
```

It works the same with `deactivate(clients, 7)` as with `deactivate(clients.With(tx), 7)`.

## Without `With`: `OpenAll`

If the program has more than one table, the most convenient thing is to put them all in a
struct. `goisam.Tables` is embedded in it with the name of the struct itself, and the tag
of each field is the name of the table:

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

// Outside a transaction, each operation is its own.
anna, err := shop.Clients.Get(7)
if err != nil {
	return err
}

// Inside, s already has all the tables ready.
err = shop.Update(func(s *Shop) error {
	anna.Zone++
	if err := s.Clients.Update(&anna); err != nil {
		return err
	}
	return s.Invoices.Insert(&Invoice{ClientID: anna.ID, Date: time.Now()})
})
```

- `OpenAll` creates or adapts all the tables in a single transaction: if one does not
  match, none is touched. With [`MustExist`](07-file.md#mustexist) it does not create them.
- `shop.View` does the same for reading.
- `shop.Update` is the transaction, and `s.Clients.Update(&anna)` replaces a record, as
  `clients.Update` does outside: they share the name but not the job.
- Within a transaction, `s.Update` and `s.View` **carry on in it**, instead of opening
  another one. You can write methods of `Shop` that use `Update` and call them on their own
  or from another one. The example in [Relating tables](06-relations.md) does it.
- Without a tag, the table is named after the field. With `goisam:"-"`, the field is not
  opened.
- The struct can have other fields. Within a transaction, `s` is a copy of it: if you
  change one of those fields there, it will not be seen outside. A `sync.Mutex`, for
  example, has to be there as a pointer.
- `shop.With(tx)` is for when you already have a `tx` from `db.Update`.

### A field for each index

The name of an index in `By("client")` is a text: if it is misspelt, the program compiles, and the
error comes when that query is made. If the struct has a `goisam.Query` field for the index, the
name is written only once, in its tag, with that of the table:

```go
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients"`
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`

	InvoicesByClient goisam.Query[Invoice] `goisam:"invoices,index=client"`
}

shop, err := goisam.OpenAll[Shop](db)
if err != nil {
	return err
}
n, err := shop.InvoicesByClient.Eq(7).Count() // the same as shop.Invoices.By("client")
fmt.Println(n, err)
```

- If the name of the field is misspelt, the program does not compile. If it is that of the index in
  the tag, `OpenAll` gives `ErrNoIndex`, and touches no table.
- It is a query like the one `By` returns: `Eq`, `Where`, `Reverse` or `GroupBy` work the same, and
  they do not change the field.
- Within a transaction, use the one from `s`, as with the tables: `s.InvoicesByClient`.
- The types of the values are still checked when the query is made: `Eq("seven")` compiles.
- It is optional, and `By` still works.

## Return the errors

Within a transaction, an operation that fails (for example, an `Insert` with a repeated
key) does not undo the previous ones. If you want to undo everything, return the error. If
you want to ignore it, you can go on:

```go
err := db.Update(func(tx *goisam.Tx) error {
	clients := clients.With(tx)
	for _, name := range []string{"Anna", "Biel"} {
		err := clients.Insert(&Client{Name: name})
		if errors.Is(err, goisam.ErrDuplicate) {
			continue // it was already there: go on with the others
		}
		if err != nil {
			return err // everything is undone
		}
	}
	return nil
})
```

Be careful: an `Insert` of several records, or an `Update` or `Delete` of a query, within a
transaction can fail when it has already done some of them. If you ignore the error, those
will be saved.

## Reading: `View`

To read several things that must agree with each other:

```go
err := db.View(func(tx *goisam.Tx) error {
	clients, invoices := clients.With(tx), invoices.With(tx)
	c, err := clients.Get(7)
	if err != nil {
		return err
	}
	n, err := invoices.By("client").Eq(c.ID).Count()
	if err != nil {
		return err
	}
	fmt.Println(c.Name, "has", n, "invoices")
	return nil
})
```

Within a `View`, everything is seen as it was when it started, even if somebody else writes
in the meantime. It is also faster than doing many separate reads.

Trying to write within a `View` gives `ErrReadOnly`.

## Who waits for whom

- **There is only one `Update` at a time.** The others wait for their turn.
- **`View` never waits**, and makes nobody wait. There can be as many as needed at once.

That is why `Update` should be short. Do not make network requests or wait for the user in
it: prepare what you need beforehand.

`View` should be short too, for another reason: while one is open, the space that is being
freed cannot be reused and the file grows. A `for` over `All()` counts as an open `View`
while the loop lasts.

If there are `Update` calls longer than 30 seconds, raise `Options.BusyTimeout`.

## Cancelling

`UpdateContext` and `ViewContext` are `Update` and `View` with a `context.Context`. When it ends,
they stop: while they wait for the turn, while the queries of the function read, and right
before the commit. Then nothing is saved, and they return `ctx.Err()`:

```go
// ctx is, for example, the r.Context() of an HTTP request
err := db.UpdateContext(ctx, func(tx *goisam.Tx) error {
	return clients.With(tx).Insert(&Client{Name: "Anna"})
})
if errors.Is(err, context.Canceled) {
	return nil // the client has gone: nothing has been saved
}
```

- Once the commit has started, it goes on to the end.
- Within the function, `tx.Context()` gives the context back.
- With `OpenAll`, there are `shop.UpdateContext` and `shop.ViewContext`.
- For a query on its own, there is [`WithContext`](04-queries.md#cancelling).
- What reads the whole file can also be stopped: `db.CheckContext`, `db.CopyToContext`,
  `db.BackupContext`, `goisam.RestoreContext` and `goisam.UpgradeContext`. No file is left halfway.

## Goroutines

`DB`, `Store` and `Query` can be used from several goroutines at once. What comes from a
transaction (`tx` and the `Store` values made with `With`) belongs only to the goroutine
that received the function, and only while it lasts.

```go
var wg sync.WaitGroup
for i := range 10 {
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := clients.Insert(&Client{Name: fmt.Sprint("Client ", i)}); err != nil {
			log.Print(err)
		}
	}()
}
wg.Wait()
```

They write one after the other, but they **share the wait for the disk**: those that commit while the
disk is busy all reach it together the next time. That is why a web server with many small writes goes
much faster than one goroutine making them one by one. With a single one there is nothing to share.

- `Update` still returns only when its data is on disk.
- Whoever reads only sees what is already there. A write that comes after sees everything before it,
  and does not end until that is on disk too.
- With [`Shared`](07-file.md#several-processes) each `Update` waits on its own.

## Modifying while looping

Outside a transaction it is allowed: the loop sees the data as it was at the start.

```go
for c, err := range clients.All() {
	if err != nil {
		return err
	}
	c.Zone = len(c.City)
	if err := clients.Update(&c); err != nil {
		return err
	}
}
```

But each `Update` is a transaction of its own, which waits for the disk. For a bulk change,
`clients.By("").Update(...)` is faster and safer. See
[Modifying and deleting in bulk](04-queries.md#modifying-and-deleting-in-bulk).

Within a transaction, if you change the fields of the index you are walking, a record can
come up again later on.

Next: [Relating tables](06-relations.md).
