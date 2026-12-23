# 1. First steps

**English** · [Català](../ca/01-first-steps.md) · [Español](../es/01-first-steps.md)

## Installing it

Go 1.26 or later is required.

```
go get github.com/jncss/goisam
```

## A complete program

Define a struct, open a file and you can start saving data to it:

```go
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

type Client struct {
	ID   int64  `goisam:"id,key,serial"` // primary key, numbered automatically
	Name string `goisam:"name"`
	City string `goisam:"city,index"` // it can be searched quickly
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "example") // just to try it; normally, a fixed path
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	// Opens the file, or creates it if it does not exist.
	db, err := goisam.Open(filepath.Join(dir, "data.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()

	// Opens the table, or creates it from the struct.
	clients, err := goisam.OpenStore[Client](db, "clients")
	if err != nil {
		return err
	}

	// Insert: the assigned number ends up in anna.ID.
	anna := Client{Name: "Anna", City: "Girona"}
	if err := clients.Insert(&anna); err != nil {
		return err
	}
	if err := clients.Insert(&Client{Name: "Biel", City: "Reus"}, &Client{Name: "Carla", City: "Girona"}); err != nil {
		return err
	}
	fmt.Println("new client:", anna.ID, anna.Name)

	// Read by primary key and modify.
	biel, err := clients.Get(2)
	if err != nil {
		return err
	}
	biel.City = "Vic"
	if err := clients.Update(&biel); err != nil {
		return err
	}

	// Search by an index.
	for c, err := range clients.By("city").Eq("Girona").All() {
		if err != nil {
			return err
		}
		fmt.Println("from Girona:", c.Name)
	}

	// Delete.
	if err := clients.Delete(anna.ID); err != nil {
		return err
	}
	n, err := clients.By("").Count()
	if err != nil {
		return err
	}
	fmt.Println("left:", n)
	return nil
}
```

It writes:

```text
new client: 1 Anna
from Girona: Anna
from Girona: Carla
left: 2
```

## The pieces

- **`DB`** is the open file. Open it once when the program starts and share it: all
  the goroutines can use it at the same time.
- **`Store[T]`** is a table seen as a collection of `T` structs. It can also be kept
  in a variable and shared.
- **`Query[T]`** is a query: it comes from `By`, `Where` or `OrderBy`.
- **`Tx`** is a transaction, for when several operations must go together.

When `Insert`, `Update` or `Delete` return without an error, the data is already on
disk, unless you open the file with [`SyncEvery`](07-file.md#syncevery).

Next: [Structs and tags](02-structs.md).
