# 4. Queries

**English** · [Català](../ca/04-queries.md) · [Español](../es/04-queries.md)

A query is built by chaining methods, and it reads nothing until you ask for its
result:

```go
young, err := clients.
	By("city").Eq("Girona").
	Where(func(c *Client) bool { return c.Age < 30 }).
	OrderBy(goisam.Asc(func(c *Client) string { return c.Name })).
	Limit(10).
	Slice()
```

It is always applied in this order, however you write it: limits of the index,
`Where`, `OrderBy` and, finally, `Limit`.

## Getting the result

| Method | Returns |
|---|---|
| `All()` | An iterator, for a `for` |
| `Slice()` | A list |
| `First()` | The first record, or `ErrNotFound` |
| `Count()` | How many there are |
| `Keys()` | The values of the index and the primary key, without reading the records |

`All` reads the records as you ask for them, and does not keep them all in memory. Each
iteration gives a record and an error:

```go
for c, err := range clients.All() {
	if err != nil {
		return err
	}
	fmt.Println(c.ID, c.Name)
}
```

`clients.All()` is the same as `clients.By("").All()`.

## By index

`By("index name")` walks the table in the order of that index, and `By("")` in that of
the primary key. These methods narrow it down:

| Method | Selects |
|---|---|
| `Eq(v)` | Those equal to `v` |
| `Prefix(v)` | The strings that begin with `v` |
| `From(v)`, `To(v)` | From `v` and up to `v`, inclusive |
| `After(v)`, `Before(v)` | After `v` and before `v`, exclusive |
| `AfterRecord(&r)` | Those that come after a record. It is for [pagination](09-recipes.md#pagination) |

This is very fast, however large the table is, because only what is needed is read:

```go
// The clients who joined in 2026.
start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
end := start.AddDate(1, 0, 0)
joined, err := clients.Where(func(c *Client) bool {
	return !c.Since.Before(start) && c.Since.Before(end)
}).Slice() // this way they are all read

// The same with the "since" index. As it is desc, From is the newest date.
joined, err = clients.By("since").After(end).To(start).Slice()
```

Be careful with `:desc` indexes: the limits follow the order of the index, and therefore
`From` is the largest value and `To` the smallest. In the example, `After(end)` means
“after, in the order of the index”, that is, dates before `end`.

### Indexes on several fields

You can give all the values or only the first ones:

```go
ix := clients.By("city_name")
all, err := ix.Eq("Girona").Slice()                           // sorted by name
annas, err := ix.Eq("Girona", "Anna").Slice()                 // only the Annas
some, err := ix.From("Girona", "A").To("Girona", "M").Slice() // from A to M
bs, err := ix.Prefix("Girona", "B").Slice()                   // they begin with B
```

### Searching for `nil`

```go
withoutTaxID, err := clients.By("taxid").Eq(nil).Slice()
withTaxID, err := clients.By("taxid").After(nil).Slice() // nil values go first
```

### The types of the values

Integers can be given in any integer type: `Eq(7)` works with an `int64` or a `uint`
field. Other types must match that of the field; otherwise, you get `ErrKeyType`. An
index that does not exist gives `ErrNoIndex`: with [a field for each index](05-transactions.md#a-field-for-each-index)
you find out when the program starts.

## Filtering

`Where` accepts any condition, on any field:

```go
q := clients.Where(func(c *Client) bool {
	return c.Age >= 18 && strings.Contains(c.Name, "Anna")
})
```

It reads all the records that the index has not ruled out. In a table with 200,000
records that is about 50 ms; if it has many more, or if it is done very often, narrow it
down first with an index:

```go
q := clients.By("city").Eq("Girona").Where(func(c *Client) bool { return c.Age >= 18 })
```

If you chain more than one, they must all be satisfied. The function must not modify the
record.

## Sorting

If there is an index with the order you want, `By` is the best option: the records are
already sorted there. For any other order there is `OrderBy`:

```go
q := clients.OrderBy(
	goisam.Desc(func(c *Client) int { return c.Age }),
	goisam.Asc(func(c *Client) string { return c.Name }),
)
```

Each criterion breaks the ties of the previous one. `Asc` and `Desc` work for numbers and
strings. For everything else, write the comparison:

```go
q := clients.OrderBy(func(a, b *Client) int { return a.Since.Compare(b.Since) })
```

Strings are sorted byte by byte: upper case goes before lower case, and letters with
accents at the end. To sort them as in a printed list, use `goisam.Fold`, which turns them
into lower case and removes the accents, or a [text index](02-structs.md#text-indexes):

```go
q := clients.OrderBy(goisam.Asc(func(c *Client) string { return goisam.Fold(c.Name) }))
```

`OrderBy` has to read everything and keep it in memory before giving the first record. With
`Limit` it keeps far fewer.

`Reverse()` turns the result around, whether the order is that of an index or of `OrderBy`:

```go
last, err := clients.By("").Reverse().Limit(5).Slice() // the last five
```

## Adding up and grouping

`goisam.Sum` adds up a value of each record of the query:

```go
total, err := goisam.Sum(invoices.By("client").Eq(7),
	func(i *Invoice) int64 { return i.Total })
```

`goisam.GroupBy` does it by groups. You have to tell it what the records of a group have in
common and which value to add up:

```go
perClient, err := goisam.GroupBy(invoices.By("client"),
	func(i *Invoice) int64 { return i.ClientID },
	func(i *Invoice) int64 { return i.Total })
for _, g := range perClient {
	fmt.Println(g.Key, g.Count, g.Sum, g.Min, g.Max, g.Mean())
}
```

To count, `goisam.CountBy`:

```go
perCity, err := goisam.CountBy(clients.By(""), func(c *Client) string { return c.City })
for _, g := range perCity {
	fmt.Println(g.Key, g.Count)
}
```

And `goisam.Summarize` is like `Sum`, but it also gives `Count`, `Min`, `Max` and `Mean()`.

- They work with any query, also with `Where`, `Limit` or within a transaction. For the
  whole table, `By("")`.
- The groups come out in the order in which the query finds them: with `By("client")`, by
  client. For another order, such as from most to least, use `slices.SortFunc`.
- To group by month, the key can be `i.Date.Format("2006-01")`. For more than one thing at
  once, a struct.
- The key cannot be a pointer: return the value, and decide what to do with `nil`.
- They have to read all the records of the query, but in memory they only keep a summary per
  group. Counting them all is faster with `Count()`.
- If the sum does not fit in the type, you get `ErrSumOverflow`. With money, add up cents in
  an `int64`: `float64` does not add up decimals exactly.

## Slow queries

`Explain` runs a query and tells how many records it had to read to find those it returns:

```go
fromVic := clients.Where(func(c *Client) bool { return c.City == "Vic" })
plan, err := fromVic.Explain()
if err != nil {
	return err
}
fmt.Println(plan) // clients by primary key: 20000 read, 36 returned, 7.011ms
```

If it reads many more than it returns, an index is missing. Here, one on the city: with
`clients.By("city").Eq("Vic")` it would read 36.

- If it says `sorted in memory`, there is an `OrderBy`. With an index in that order, a `Limit(20)`
  would only read 20.
- Try it with as many records as there will really be: with few, everything is fast.
- The result is a `goisam.Plan`, with `Read`, `Returned` and the other fields. In a test, you can
  check that an important query does not read too much.
- For an `Update` or a `Delete`, call `Explain` on the same query before: it modifies nothing.

## Modifying and deleting in bulk

A query can also modify or delete the records it selects. These methods return how many
they touched:

```go
n, err := clients.By("city").Eq("Girona").Update(func(c *Client) { c.Zone = 17 })
if err != nil {
	return err
}
fmt.Println("modified:", n)

n, err = clients.Where(func(c *Client) bool { return c.Inactive }).Delete()
```

- **It is all or nothing.** If there is an error halfway, no change remains.
- The function given to `Update` cannot change the primary key: that gives `ErrBadRow`.
- `clients.By("").Delete()` empties the table. There is no warning.
- `Delete` does not count the records that go [in cascade](06-relations.md#deleting-in-cascade).
- A `unique` field cannot be repeated even for a moment. To add 1 to all of them, start with
  the largest: `By("position").Reverse().Update(...)`.
- To empty a large table, `clients.Clear()` is better: it does not read the records, so it needs
  no memory however many there are.

## Cancelling

In a web server, if the client goes away, a long query goes on until the end. With `WithContext`
it stops, and gives `ctx.Err()` as the error:

```go
list, err := clients.By("city").Eq("Vic").WithContext(ctx).Slice() // ctx is, for example, the r.Context() of an HTTP request
```

It is also checked in `Count`, `Update` and `Delete`. Within a transaction with a context (see
[Cancelling](05-transactions.md#cancelling)), it is not needed.

## Reusing queries

Each method returns a new query and does not touch the previous one. They can be kept half
built and completed as needed:

```go
func search(clients *goisam.Store[Client], city string, onlyActive bool) ([]Client, error) {
	q := clients.By("city")
	if city != "" {
		q = q.Eq(city)
	}
	if onlyActive {
		q = q.Where(func(c *Client) bool { return !c.Inactive })
	}
	return q.Slice()
}
```

## A complete example

```go
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

type Book struct {
	ID     int     `goisam:"id,key,serial"`
	Title  string  `goisam:"title"`
	Author string  `goisam:"author,index=author_year:1"`
	Year   int     `goisam:"year,index=author_year:2,index"`
	ISBN   *string `goisam:"isbn,unique"`
}

func show(what string, q goisam.Query[Book]) {
	fmt.Println(what)
	for b, err := range q.All() {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("  %d  %s (%s)\n", b.Year, b.Title, b.Author)
	}
}

func main() {
	dir, err := os.MkdirTemp("", "books")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "books.db"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	books, err := goisam.OpenStore[Book](db, "books")
	if err != nil {
		log.Fatal(err)
	}
	isbn := "978-84-297-0000-0"
	err = books.Insert(
		&Book{Title: "La plaça del Diamant", Author: "Rodoreda", Year: 1962, ISBN: &isbn},
		&Book{Title: "Bearn", Author: "Villalonga", Year: 1956},
		&Book{Title: "Mirall trencat", Author: "Rodoreda", Year: 1974},
		&Book{Title: "Incerta glòria", Author: "Sales", Year: 1956},
		&Book{Title: "Aloma", Author: "Rodoreda", Year: 1938},
	)
	if err != nil {
		log.Fatal(err)
	}

	show("By Rodoreda, by year:", books.By("author_year").Eq("Rodoreda"))
	show("By Rodoreda, since 1960:", books.By("author_year").From("Rodoreda", 1960).To("Rodoreda"))
	show("Between 1950 and 1969:", books.By("year").From(1950).To(1969))
	show("The newest:", books.By("year").Reverse().Limit(1))
	show("With an ISBN:", books.By("isbn").After(nil))
	show("Short titles, alphabetically:", books.
		Where(func(b *Book) bool { return len(b.Title) < 15 }).
		OrderBy(goisam.Asc(func(b *Book) string { return b.Title })))
}
```

It writes:

```text
By Rodoreda, by year:
  1938  Aloma (Rodoreda)
  1962  La plaça del Diamant (Rodoreda)
  1974  Mirall trencat (Rodoreda)
By Rodoreda, since 1960:
  1962  La plaça del Diamant (Rodoreda)
  1974  Mirall trencat (Rodoreda)
Between 1950 and 1969:
  1956  Bearn (Villalonga)
  1956  Incerta glòria (Sales)
  1962  La plaça del Diamant (Rodoreda)
The newest:
  1974  Mirall trencat (Rodoreda)
With an ISBN:
  1962  La plaça del Diamant (Rodoreda)
Short titles, alphabetically:
  1938  Aloma (Rodoreda)
  1956  Bearn (Villalonga)
  1974  Mirall trencat (Rodoreda)
```

Next: [Transactions](05-transactions.md).
