# 9. Recipes

**English** · [Català](../ca/09-recipes.md) · [Español](../es/09-recipes.md)

## Pagination

`AfterRecord` goes on after a record, in the order the query has. For example, with an index
on the date of the invoices:

```go
func page(invoices *goisam.Store[Invoice], last *Invoice) ([]Invoice, error) {
	return invoices.By("date").AfterRecord(last).Limit(20).Slice()
}
```

The first page is `page(invoices, nil)`, and for the next ones you give it the last invoice of
the previous page. With an index it costs the same for the first page as for the thousandth.

- It works with any query, also with `Eq`, `Where` or `Reverse`. With `OrderBy` it does too, but
  each page has to read all the records.
- None is repeated or skipped, even if several have the same date, or if somebody inserts or
  deletes invoices in the meantime.
- For the previous page, use `Reverse()` with the first invoice of the current one. They come
  out backwards: turn them around with `slices.Reverse`.

In a web page, the link only needs to carry the ID of the last one:

```go
func clientPage(invoices *goisam.Store[Invoice], clientID, lastID int64) ([]Invoice, error) {
	var last *Invoice // nil = the first page
	if lastID != 0 {
		inv, err := invoices.Get(lastID)
		if err != nil {
			return nil, err
		}
		last = &inv
	}
	return invoices.By("client").Eq(clientID).AfterRecord(last).Limit(20).Slice()
}
```

## Searching by prefix

With an index that begins with the text field, or that has it after the fields that are given
whole:

```go
func byPrefix(clients *goisam.Store[Client], city, prefix string) ([]Client, error) {
	return clients.By("city_name").Prefix(city, prefix).Slice()
}
```

## Searching ignoring accents and case

To search for the whole string, or for how it begins, use a
[text index](02-structs.md#text-indexes). It is good for completing what is typed in a search box:

```go
type Person struct {
	ID   int64  `goisam:"id,key,serial"`
	Name string `goisam:"name,index:text"`
}

func complete(people *goisam.Store[Person], typed string) ([]Person, error) {
	return people.By("name").Prefix(typed).Limit(10).Slice()
}
```

To find it in the middle of the string, all the records have to be looked at:

```go
func contains(clients *goisam.Store[Client], text string) ([]Client, error) {
	text = goisam.Fold(text)
	return clients.Where(func(c *Client) bool {
		return strings.Contains(goisam.Fold(c.Name), text)
	}).Slice()
}
```

## Counters

Read and write in a single transaction. Even with many goroutines at once, none is lost:

```go
type Counter struct {
	Name string `goisam:"name,key"`
	N    int64  `goisam:"n"`
}

func add(db *goisam.DB, counters *goisam.Store[Counter], name string) (int64, error) {
	var n int64
	err := db.Update(func(tx *goisam.Tx) error {
		counters := counters.With(tx)
		c, err := counters.Get(name)
		if err != nil && !errors.Is(err, goisam.ErrNotFound) {
			return err
		}
		c.Name = name // if it was not there, everything is zero
		c.N++
		n = c.N
		return counters.Upsert(&c)
	})
	return n, err
}
```

## Not overwriting somebody else's changes

If a user edits a card for minutes, a transaction cannot stay open all that time. A version number
detects whether somebody else has saved it in the meantime:

```go
type Card struct {
	ID      int64  `goisam:"id,key,serial"`
	Version int    `goisam:"version"`
	Text    string `goisam:"text"`
}

var errChanged = errors.New("somebody else has modified the card")

func save(db *goisam.DB, cards *goisam.Store[Card], c *Card) error {
	return db.Update(func(tx *goisam.Tx) error {
		cards := cards.With(tx)
		current, err := cards.Get(c.ID)
		if err != nil {
			return err
		}
		if current.Version != c.Version {
			return errChanged
		}
		updated := *c
		updated.Version++
		if err := cards.Update(&updated); err != nil {
			return err
		}
		*c = updated
		return nil
	})
}
```

## Loading a large file

In batches, so that it does not all have to be in memory. If it is cut halfway, the previous batches
are already saved:

```go
func load(clients *goisam.Store[Client], r io.Reader) error {
	rows := csv.NewReader(r)
	var batch []*Client
	for {
		row, err := rows.Read()
		end := err == io.EOF
		if err != nil && !end {
			return err
		}
		if !end {
			if len(row) < 2 {
				return fmt.Errorf("missing columns: %q", row)
			}
			batch = append(batch, &Client{Name: row[0], City: row[1]})
		}
		if len(batch) == 10000 || end {
			if err := clients.Insert(batch...); err != nil {
				return err
			}
			batch = batch[:0]
		}
		if end {
			return nil
		}
	}
}
```

## Data that expires

With an index on the date, deleting the old records does not read the rest:

```go
type Session struct {
	Key     string    `goisam:"key,key"`
	Expires time.Time `goisam:"expires,index"`
}

func clean(sessions *goisam.Store[Session]) (int, error) {
	return sessions.By("expires").To(time.Now()).Delete()
}
```

## A web server

The `Store` is shared among all the requests:

```go
func server(clients *goisam.Store[Client]) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /clients/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.Error(w, "invalid identifier", http.StatusBadRequest)
			return
		}
		c, err := clients.Get(id)
		switch {
		case errors.Is(err, goisam.ErrNotFound):
			http.NotFound(w, r)
		case err != nil:
			log.Print(err)
			http.Error(w, "internal error", http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(c)
		}
	})
	return mux
}
```

## Tests

Each test with its own database [in memory](07-file.md#in-memory), without files to delete:

```go
func newDB(t *testing.T) *goisam.DB {
	t.Helper()
	db, err := goisam.OpenMemory(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
```

If the test has to close the database and open it again, it needs a file: use
`goisam.Open(filepath.Join(t.TempDir(), "test.db"), &goisam.Options{NoSync: true})`. `NoSync`
makes it much faster.

Next: [Tables without structs](10-dynamic-tables.md).
