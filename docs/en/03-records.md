# 3. Saving and reading records

**English** · [Català](../ca/03-records.md) · [Español](../es/03-records.md)

| Method | If it exists | If it does not exist |
|---|---|---|
| `Insert` | `ErrDuplicate` | Adds it |
| `Update` | Replaces it | `ErrNotFound` |
| `Modify` | Changes it | `ErrNotFound` |
| `Upsert` | Replaces it | Adds it |
| `Delete` | Deletes it, or `ErrInUse` if another one has a [reference](06-relations.md#references) to it | `ErrNotFound` |
| `Get` | Returns it | `ErrNotFound` |

“Exists” means that there is a record with the same primary key.

## Inserting

```go
anna := Client{Name: "Anna", City: "Girona", Since: time.Now()}
if err := clients.Insert(&anna); err != nil {
	return err
}
fmt.Println(anna.ID) // the assigned number
```

It takes the address so that it can write the number there. It accepts several
records, and **inserts all of them or none**:

```go
var recs []*Client
for _, name := range []string{"Biel", "Carla", "David"} {
	recs = append(recs, &Client{Name: name, City: "Vic"})
}
err := clients.Insert(recs...)
```

Inserting them together is far faster than one by one, because the disk is waited for
only once. See [Speed](07-file.md#speed).

## Reading

```go
c, err := clients.Get(7)
if errors.Is(err, goisam.ErrNotFound) {
	fmt.Println("there is no client 7")
	return nil
}
if err != nil {
	return err
}
fmt.Println(c.Name)
```

If the key has several fields, they are all given in order:

```go
line, err := lines.Get(invoiceID, 1)
```

To know only whether a record is there, without reading it, there is `Exists`:
`ok, err := clients.Exists(7)`.

`Get` returns a copy: modifying it does not change the database until you call
`Update`.

## Modifying

To change something in a record that is already saved, `Modify` is the best option. It reads
it, gives it to the function and saves it as the function leaves it:

```go
err := clients.Modify(func(c *Client) { c.City = "Olot" }, 7)
```

Nobody else can change it in between, so no change of another goroutine is lost. The
function must not use the database. If it has to look at something else, or be able to back
out, do it in [a transaction](05-transactions.md).

`Update` replaces the whole record. It is for when you already have it complete:

```go
c, err := clients.Get(7)
if err != nil {
	return err
}
c.City = "Olot"
err = clients.Update(&c)
```

If you made a new one with only the ID and the city, the other fields would become zero. And
if another goroutine modified the same client between the `Get` and the `Update`, its change
would be lost.

The primary key cannot be modified: `Modify` gives `ErrBadRow`. You have to delete the record
and insert another one, within a transaction.

## Inserting or modifying

`Upsert` is handy for loading data that can come repeated, as when synchronizing with
another system:

```go
type Product struct {
	Code string `goisam:"code,key"`
	Name string `goisam:"name"`
}

products, err := goisam.OpenStore[Product](db, "products")
if err != nil {
	return err
}
err = products.Upsert(&Product{"A1", "Chair"}, &Product{"A2", "Table"})
```

## Deleting

```go
err := clients.Delete(7)
if errors.Is(err, goisam.ErrNotFound) {
	err = nil // it was already gone
}
```

To modify or delete many records at once, see
[Queries](04-queries.md#modifying-and-deleting-in-bulk).

## Repeated values

`ErrDuplicate` comes up both when the primary key is repeated and when a `unique`
field is. To know which one, ask for the `goisam.ConflictError` that the error
carries:

```go
taxID := "12345678Z"
err := clients.Insert(&Client{Name: "Eva", TaxID: &taxID})
var c *goisam.ConflictError
if errors.As(err, &c) && c.Index == "taxid" {
	return fmt.Errorf("tax ID %v belongs to another client", c.Values[0])
}
```

See [Knowing what failed](08-errors.md#knowing-what-failed).

## Validating before saving

If the struct has a `Validate() error` method, goisam calls it before saving each
record, and does not save it if it returns an error. That way the rule is in a single
place:

```go
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/jncss/goisam"
)

type Product struct {
	Code  string `goisam:"code,key"`
	Name  string `goisam:"name"`
	Price int64  `goisam:"price"` // in cents
}

var ErrPrice = errors.New("the price cannot be negative")

func (p *Product) Validate() error {
	p.Name = strings.TrimSpace(p.Name) // it can also fix the record
	if p.Name == "" {
		return fmt.Errorf("product %q has no name", p.Code)
	}
	if p.Price < 0 {
		return ErrPrice
	}
	return nil
}

// The compiler checks that the signature is the right one.
var _ goisam.Validator = (*Product)(nil)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "products")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "products.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()
	products, err := goisam.OpenStore[Product](db, "products")
	if err != nil {
		return err
	}

	if err := products.Insert(&Product{"A1", "  Chair ", 4950}); err != nil {
		return err
	}
	p, err := products.Get("A1")
	if err != nil {
		return err
	}
	fmt.Printf("%q\n", p.Name)

	err = products.Insert(&Product{"A2", "", 100})
	fmt.Println(err)
	fmt.Println(errors.Is(err, goisam.ErrInvalid))

	// Also in a query: it modifies none.
	_, err = products.By("").Update(func(p *Product) { p.Price -= 5000 })
	fmt.Println(errors.Is(err, ErrPrice))
	return nil
}
```

It writes:

```text
"Chair"
goisam: invalid record: product "A2" has no name
true
true
```

- It is called in `Insert`, `Update`, `Modify`, `Upsert` and the `Update` of a query. If several
  records are saved at once, `Insert`, `Update` and `Upsert` validate them all before
  saving any.
- It is not called when reading or deleting, and the records that were already there
  are not checked. Nor with [tables without structs](10-dynamic-tables.md) or with
  `goisam load`.
- When inserting, a `serial` field is still 0.
- Do not use the database in it. To check that another record exists there are
  [references](06-relations.md#references).
- If it comes from an embedded struct, it is called too, unless yours has its own: then
  you have to call it yourself.

Next: [Queries](04-queries.md).
