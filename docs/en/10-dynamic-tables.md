# 10. Tables without structs

**English** · [Català](../ca/10-dynamic-tables.md) · [Español](../es/10-dynamic-tables.md)

If you do not know the fields when writing the program (for example, in a tool that opens any
file), you can work directly with the tables. A record is a list of values, in the order of the
fields.

**For a normal program `OpenStore` is better.** The tables are the same: both ways can be used at
once. But here the [`Validate`](03-records.md#validating-before-saving) of no struct is called.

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

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "tables")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "tables.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()

	err = db.Update(func(tx *goisam.Tx) error {
		t, err := tx.CreateTable(goisam.Def{
			Name: "readings",
			Fields: []goisam.Field{
				{Name: "id", Kind: goisam.Int64, Serial: true},
				{Name: "sensor", Kind: goisam.String},
				{Name: "degrees", Kind: goisam.Float64, Nullable: true},
			},
			Key: []goisam.KeyField{{Name: "id"}},
			Indexes: []goisam.Index{
				{Name: "sensor", Fields: []goisam.KeyField{{Name: "sensor"}, {Name: "degrees", Desc: true}}},
			},
		})
		if err != nil {
			return err
		}
		for _, row := range [][]any{
			{nil, "kitchen", 21.5}, // nil in the serial: the next number
			{nil, "kitchen", 23.0},
			{nil, "balcony", 12.25},
			{nil, "kitchen", nil},
		} {
			if err := t.Insert(row...); err != nil {
				return err
			}
		}
		// Adding a field does not rewrite any record.
		return t.AddField(goisam.Field{Name: "valid", Kind: goisam.Bool, Default: true})
	})
	if err != nil {
		return err
	}

	return db.View(func(tx *goisam.Tx) error {
		names, err := tx.Tables()
		if err != nil {
			return err
		}
		for _, name := range names {
			t, err := tx.Table(name)
			if err != nil {
				return err
			}
			fmt.Println(name, t.Columns())
		}

		t, err := tx.Table("readings")
		if err != nil {
			return err
		}
		c, err := t.Cursor("sensor")
		if err != nil {
			return err
		}
		for ok := c.Seek("kitchen"); ok && c.Matches("kitchen"); ok = c.Next() {
			row, err := c.Row()
			if err != nil {
				return err
			}
			fmt.Println(row...)
		}
		return c.Err()
	})
}
```

It writes:

```text
readings [id sensor degrees valid]
2 kitchen 23 true
1 kitchen 21.5 true
4 kitchen <nil> true
```

## Types

| `Kind` | It is read as |
|---|---|
| `Int64` | `int64` |
| `Uint64` | `uint64` |
| `Float64` | `float64` |
| `String` | `string` |
| `Bytes` | `[]byte` |
| `Bool` | `bool` |

A `NULL` is read as `nil`. `Store` saves `time.Time` as `Int64`, in microseconds since 1970, and
`json` fields as `String`. `Field.Time` tells which `Int64` are dates: the value you read and write
is still an `int64`, but the tool shows it as a date.

## Tables

`tx.Table(name)` opens a table and `tx.CreateTable(def)` creates it. They are only valid within
the transaction. `tx.DropTable(name)` drops it with all its data, unless another one refers to it.
From outside the program, the tool does it with [`goisam drop`](07-file.md#the-goisam-tool).
`tx.RenameTable(old, name)` changes its name, and the `ref` that point to it.
A name can have up to `goisam.MaxName` bytes, 64.

| Method of `Table` | |
|---|---|
| `Insert`, `Update`, `Upsert` | They take one value per field, in order |
| `InsertSerial` | Like `Insert`, and returns the assigned number |
| `Get`, `Delete` | They take the primary key |
| `DeleteAll` | Deletes several keys at once, or none |
| `Columns`, `Def` | The names of the fields, or the whole definition |
| `AddField`, `DropField` | Adding or removing a field |
| `RenameField`, `RenameIndex` | Changing the name of a field or an index, without touching the data |
| `AddIndex`, `DropIndex` | Creating or dropping an index |
| `AddRef`, `DropRef` | Setting or removing a [reference](06-relations.md#references) |
| `SetTime` | Telling whether an `Int64` field is a date |
| `LastSerial`, `AdvanceSerial` | Reading the numbering or moving it forward |

`DropField` is the only way to really remove a field, because `OpenStore` never does it. It shifts
the position of the fields after it.

To add a field that is not `Nullable` you have to give it a `Default`, which is what the existing
records will have.

A reference can be defined with `Field.Ref` when creating the table, if the other one already
exists. If they refer to each other, create both and call `AddRef` afterwards. `Field.Cascade` is
the `cascade` of the tag.

## Cursors

`t.Cursor("index")`, or `t.Cursor("")` for the primary key, walks the table in order. It has to be
positioned before reading:

| Method | Goes to |
|---|---|
| `First`, `Last` | The first or the last one |
| `Next`, `Prev` | The next or the previous one |
| `Seek(v)` | The first one that matches `v` or comes after it |
| `SeekGT(v)` | The first one after `v` |
| `SeekLE(v)` | The last one that matches `v` or comes before it |
| `SeekLT(v)` | The last one before `v` |

They all return `false` if there is no record. It can be the end or an error: after the loop, always
check `c.Err()`.

`Row` reads the record and `Key` only the key of the index, which is faster. In a field of the index
with `KeyField.Text`, `Key` gives the simplified string.

`Matches(v)` tells whether the current record has these values in the first fields of the index.

To search by prefix, the last value must be a `goisam.Prefix`: `c.Seek(goisam.Prefix("An"))` and
`c.Matches(goisam.Prefix("An"))`.

Next: [Architecture and file format](11-file-format.md).
