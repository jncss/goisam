# 6. Relating tables

**English** · [Català](../ca/06-relations.md) · [Español](../es/06-relations.md)

A relation is a field with the key of the other table, and an index to find them. To
read two tables together there are [`Join` and `JoinMany`](#reading-two-tables-together).
For anything else, use a loop: as everything happens within the same process, doing one
lookup per record costs microseconds at most.

| Relation | How it is done |
|---|---|
| A client has many invoices | `Invoice.ClientID` with `index` and `ref=clients` |
| An invoice has many lines | `Line` with key `(InvoiceID, Num)` and `ref=invoices:cascade`: no index needed |
| Many to many | A separate table with both identifiers in the key |

## References

With `ref=table`, goisam checks that the other record exists:

```go
type Order struct {
	ID       int64  `goisam:"id,key,serial"`
	ClientID int64  `goisam:"client,index,ref=clients"`
	Agent    *int64 `goisam:"agent,index,ref=clients"` // it can be nil
}

orders, err := goisam.OpenStore[Order](db, "orders")
if err != nil {
	return err
}
err = orders.Insert(&Order{ClientID: 99})
if errors.Is(err, goisam.ErrNoRef) {
	fmt.Println("there is no client 99")
}
err = clients.Delete(7)
if errors.Is(err, goisam.ErrInUse) {
	fmt.Println("client 7 has orders")
}
```

- **The field** must have `index` or `unique`, or be the first one of the primary key.
  Otherwise, deleting a client would mean looking at all the orders.
- **The other table** must have a primary key of a single field, of the same type. It can be
  the same table: `Boss *int64` with `ref=employees`.
- **If it can be missing**, use a pointer. `0` does not mean “none”: record 0 would be looked
  up.
- **The order matters.** First the client is inserted and then the order, and they are deleted
  the other way round. Those deleted at once by the `Delete` of a query can refer to each
  other, in any order.
- **When opening the tables**, `OpenStore` needs the other one to exist already. `OpenAll`
  accepts any order.
- **In a table with data**, adding `ref` checks all of it. If any record does not comply, it
  gives `ErrNoRef` and nothing changes.

### Deleting in cascade

The lines make no sense without the invoice. With `:cascade`, deleting the invoice deletes
them automatically:

```go
type InvoiceLine struct {
	InvoiceID   int64  `goisam:"invoice,key:1,ref=invoices:cascade"`
	Num         int    `goisam:"num,key:2"`
	Description string `goisam:"description"`
}
```

- The tag goes in the table that **disappears**, and tells what it depends on.
- The cascade goes on: if other records depend on the lines, they go too.
- It is all or nothing. If any of those that must go has a reference to it without `cascade`,
  you get `ErrInUse` and nothing is deleted.
- There is no warning about how many it deletes. Use it where the record is a part of the
  other one, like the lines, and not where it is something in itself, like the invoices of a
  client.
- All the records that must go are gathered before deleting any: if there are millions,
  memory is needed for their keys.

## Reading two tables together

`Join` gives each record of a query with the one it refers to. You tell it the name of the
field that has the `ref`:

```go
for p, err := range goisam.Join(invoices.By("date").Limit(20), "client", clients) {
	if err != nil {
		return err
	}
	fmt.Println(p.Left.ID, p.Right.Name) // p.Right is a *Client
}
```

`JoinMany` goes the other way: each record with all those that refer to it.

```go
for p, err := range goisam.JoinMany(clients.By("city").Eq("Girona"), invoices, "client") {
	if err != nil {
		return err
	}
	fmt.Println(p.Left.Name, len(p.Right)) // p.Right is an []Invoice
}
```

- **The field must have `ref`** to the other table. Otherwise the loop gives `ErrSchema`.
- **The query decides** which records come out and in what order. To filter by the other
  table, start from it: the second example gives the invoices of the clients of Girona.
- **In `Join`, `Right` is `nil`** only if the field is: a pointer without a value.
- **In `JoinMany`, those without any also come out**, with an empty `Right`. Its order is
  that of the primary key, if it begins with the field, or else that of the first index of
  the struct that begins with it. With `index=client_date:1` and `index=client_date:2:desc`,
  each client has its invoices from newest to oldest.
- **Everything is read in a single transaction**, so the two tables always match. Within an
  `Update`, use [`With`](05-transactions.md#always-use-with) or `OpenAll` as always.
- **To sort by the other table**, keep the pairs in a slice and sort it with `slices`.

## A complete example

Clients, invoices and lines. It creates an invoice with its lines, reads it and redoes it. The
lines go with the invoice, but a client with invoices cannot be deleted.

```go
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

type Client struct {
	ID   int64  `goisam:"id,key,serial"`
	Name string `goisam:"name"`
}

type Invoice struct {
	ID       int64 `goisam:"id,key,serial"`
	ClientID int64 `goisam:"client,index,ref=clients"`
	Total    int64 `goisam:"total"` // in cents
}

type Line struct {
	InvoiceID   int64  `goisam:"invoice,key:1,ref=invoices:cascade"`
	Num         int    `goisam:"num,key:2"`
	Description string `goisam:"description"`
	Amount      int64  `goisam:"amount"`
}

// Shop gathers the tables, and makes the rules go through a single place.
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients"`
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`
	Lines    *goisam.Store[Line]    `goisam:"lines"`
}

// Bill saves the invoice and its lines, or nothing. If the client does not exist, the
// reference makes the Insert fail.
func (s *Shop) Bill(clientID int64, lines ...Line) (Invoice, error) {
	inv := Invoice{ClientID: clientID}
	err := s.Update(func(s *Shop) error {
		for _, l := range lines {
			inv.Total += l.Amount
		}
		if err := s.Invoices.Insert(&inv); err != nil { // sets inv.ID
			return err
		}
		for i, l := range lines {
			l.InvoiceID, l.Num = inv.ID, i+1
			if err := s.Lines.Insert(&l); err != nil {
				return err
			}
		}
		return nil
	})
	return inv, err
}

// Redo replaces an invoice with a new one. As Bill carries on in this transaction, if it
// fails the old one is kept.
func (s *Shop) Redo(id int64, lines ...Line) (inv Invoice, err error) {
	err = s.Update(func(s *Shop) error {
		old, err := s.Invoices.Get(id)
		if err != nil {
			return err
		}
		if err := s.Invoices.Delete(id); err != nil { // and its lines
			return err
		}
		inv, err = s.Bill(old.ClientID, lines...)
		return err
	})
	return inv, err
}

// List writes each invoice with the name of the client and its lines.
func (s *Shop) List() error {
	return s.View(func(s *Shop) error {
		for p, err := range goisam.Join(s.Invoices.By(""), "client", s.Clients) {
			if err != nil {
				return err
			}
			inv, c := p.Left, p.Right
			fmt.Printf("Invoice %d, %s: %.2f €\n", inv.ID, c.Name, float64(inv.Total)/100)
			for l, err := range s.Lines.By("").Eq(inv.ID).All() {
				if err != nil {
					return err
				}
				fmt.Printf("  %d. %s: %.2f €\n", l.Num, l.Description, float64(l.Amount)/100)
			}
		}
		return nil
	})
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "shop")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "shop.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()
	s, err := goisam.OpenAll[Shop](db)
	if err != nil {
		return err
	}

	anna, biel := Client{Name: "Anna"}, Client{Name: "Biel"}
	if err := s.Clients.Insert(&anna, &biel); err != nil {
		return err
	}
	if _, err := s.Bill(anna.ID, Line{Description: "Chair", Amount: 4950}, Line{Description: "Table", Amount: 12000}); err != nil {
		return err
	}
	inv, err := s.Bill(biel.ID, Line{Description: "Lamp", Amount: 2500})
	if err != nil {
		return err
	}
	if err := s.List(); err != nil {
		return err
	}

	_, err = s.Bill(99, Line{Description: "Nothing", Amount: 1})
	fmt.Println("the client does not exist:", errors.Is(err, goisam.ErrNoRef))
	err = s.Clients.Delete(anna.ID)
	fmt.Println("Anna has invoices:", errors.Is(err, goisam.ErrInUse))
	fmt.Println("delete Biel's invoice:", s.Invoices.Delete(inv.ID))
	fmt.Println("delete Biel:", s.Clients.Delete(biel.ID))
	redone, err := s.Redo(1, Line{Description: "Chair", Amount: 4500})
	if err != nil {
		return err
	}
	fmt.Printf("redone invoice: %d, for %.2f €\n", redone.ID, float64(redone.Total)/100)
	n, err := s.Lines.By("").Count()
	fmt.Println("lines left:", n)
	return err
}
```

It writes:

```text
Invoice 1, Anna: 169.50 €
  1. Chair: 49.50 €
  2. Table: 120.00 €
Invoice 2, Biel: 25.00 €
  1. Lamp: 25.00 €
the client does not exist: true
Anna has invoices: true
delete Biel's invoice: <nil>
delete Biel: <nil>
redone invoice: 3, for 45.00 €
lines left: 1
```

What is worth copying from it:

- **A struct with all the tables.** `OpenAll` opens them, and `s.Update` and `s.View` give
  them within a transaction. See
  [Transactions](05-transactions.md#without-with-openall).
- **Functions made of other functions.** `Redo` calls `Bill`, which can also be called on its
  own.
- **The references in the tags.** That way there is no way to leave an invoice without a
  client, or a line without an invoice, even if the program gets it wrong.
- **The other rules, in your own functions**, within a transaction.
- **The total stored in the invoice.** It is computed only once, when it is created.

## Many to many

A student takes many courses, and a course has many students:

```go
type Enrollment struct {
	StudentID int64 `goisam:"student,key:1,ref=students:cascade"`
	CourseID  int64 `goisam:"course,key:2,index,ref=courses:cascade"`
}

enrollments, err := goisam.OpenStore[Enrollment](db, "enrollments")
if err != nil {
	return err
}
courses, err := enrollments.By("").Eq(7).Slice()        // the courses of student 7
students, err := enrollments.By("course").Eq(3).Slice() // the students of course 3
```

The key prevents enrolling the same student twice in the same course. If the student or the
course is deleted, the enrollment disappears.

## Totals and grouping

To add up or count by groups, use [`GroupBy`](04-queries.md#adding-up-and-grouping). For
anything else, a loop and a map:

```go
latest := map[int64]time.Time{} // the last invoice of each client
for inv, err := range invoices.All() {
	if err != nil {
		return err
	}
	if inv.Date.After(latest[inv.ClientID]) {
		latest[inv.ClientID] = inv.Date
	}
}
```

If the table is large and a total is needed often, store it in a field of the client and
update it in the same transaction as the invoice.

Next: [The file](07-file.md).
