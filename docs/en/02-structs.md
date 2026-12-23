# 2. Structs and tags

**English** · [Català](../ca/02-structs.md) · [Español](../es/02-structs.md)

Each exported field of the struct is a field of the table. The tag tells its name
and what is special about it:

```go
type Client struct {
	ID       int64     `goisam:"id,key,serial"`
	Name     string    `goisam:"name,index=city_name:2"`
	City     string    `goisam:"city,index,index=city_name:1"`
	TaxID    *string   `goisam:"taxid,unique"`
	Age      int       `goisam:"age"`
	Since    time.Time `goisam:"since,index:desc"`
	Zone     int       `goisam:"zone"`
	Inactive bool      `goisam:"inactive"`
	Notes    string    `goisam:"-"` // not saved
}
```

The format is `goisam:"name,option,option"`. Without a name, the Go one is used, and
a field without a tag is saved too. A malformed option gives an error when the table
is opened, so mistakes show up right away.

> Always put the name in the tag. That way you can rename the Go field without
> touching the data.

## Options

| Option | What it does |
|---|---|
| `key` | It is part of the primary key. There must be at least one. |
| `serial` | If it is 0 when inserting, it takes the next number. |
| `index` | It has an index with the same name as the field. |
| `index=name` | It is part of the index `name`. |
| `unique`, `unique=name` | Like `index`, but without repeated values. |
| `index:text`, `unique:text` | The index ignores case and accents. |
| `was=oldname` | The name the field had before. See [Renaming a field](#renaming-a-field). |
| `json` | It is stored as JSON, whatever its type. |
| `ref=table` | It must be the key of a record of that table. See [Relating tables](06-relations.md#references). |
| `ref=table:cascade` | Also, deleting that record deletes this one too. |

## Primary key

It identifies each record and cannot be repeated. It can be of any simple type:

```go
type Product struct {
	Code string `goisam:"code,key"`
	Name string `goisam:"name"`
}
```

It can have several fields. The number tells their order:

```go
type Line struct {
	InvoiceID int64 `goisam:"invoice,key:1"`
	Num       int   `goisam:"num,key:2"`
	Amount    int64 `goisam:"amount"`
}
```

Records are stored sorted by primary key. In this case, all the lines of an invoice
are together on disk and reading them is very fast.

Once the table is created, the primary key cannot be changed.

### Automatic numbering

With `serial`, an `int` or `int64` field that is 0 takes the next number, and
`Insert` writes it to the struct. The first one is 1. The numbers of deleted records
are not used again. If you set a number yourself it is respected, and the numbering
goes on from the largest one.

There can be one per table, and it does not have to be the key.

## Indexes

Without an index, finding a record by a field means looking at all of them. With an
index, it goes straight to it. In exchange, each index takes up space and makes
writing a bit slower.

An index on **several fields** is useful for searching by the first one, or by the
first and the second, but not by the second alone. The `city_name` index above gives
the clients of a city sorted by name:

```go
fromGirona, err := clients.By("city_name").Eq("Girona").Slice()
```

With `:desc`, the order is from largest to smallest. It can be combined with the
position: `index=date_amount:2:desc`.

A `unique` index prevents repeated values: inserting one gives `ErrDuplicate`. `nil`
values do not count as repeated, so there can be many clients without a tax ID.

### Text indexes

A normal index compares strings byte by byte: “Zoe” comes before “anna”, and
“Àngels”, after both. With `:text`, case and accents are ignored, both when sorting
and when searching:

```go
type Person struct {
	ID    int64  `goisam:"id,key,serial"`
	Name  string `goisam:"name,index:text"`
	Email string `goisam:"email,unique:text"`
}

people, err := goisam.OpenStore[Person](db, "people")
if err != nil {
	return err
}
found, err := people.By("name").Eq("angels").Slice() // also “Àngels” and “ÀNGELS”
```

- The record keeps the string just as you wrote it. Only the index changes.
- With `unique:text`, `Anna@example.com` and `anna@example.com` are repeated.
- It can be combined with the rest: `index=city_name:2:text`, `index:desc:text`.
- `ç` is like `c`, `ñ` like `n`, and the middle dot of the Catalan `l·l` does not
  count. It works with the Latin, Greek and Cyrillic alphabets.
- It is only for `string` fields, and not in the primary key.

`goisam.Fold(text)` does the same simplification, in case you want it in a `Where` or
an `OrderBy`.

## Types

| Go type | Comments |
|---|---|
| `int`, `int8`... `int64`, `uint`... `uint64` | |
| `float32`, `float64` | For money, use integers (cents) |
| `string`, `bool`, `[]byte` | A nil `[]byte` is read as empty |
| `time.Time` | Microsecond precision; always read in UTC |
| Types defined from these | `type State string`, `time.Duration`... |
| A pointer to any of them | Allows `nil` |
| Any other, with `json` | Lists, maps, structs... |

### Values that can be missing

A normal field always has a value: if you do not set it, `0` or `""`. To tell “I
don't know” from “zero”, use a pointer:

```go
taxID := "12345678Z"
err := clients.Insert(
	&Client{Name: "Anna", TaxID: &taxID},
	&Client{Name: "Biel"}, // TaxID is nil
)
```

`nil` values are sorted before any other value. The primary key cannot have any.

### Lists and structs

With `json` anything can be stored, but it cannot have an index:

```go
type Address struct {
	Street  string
	ZipCode string
}

type Contact struct {
	ID      int64    `goisam:"id,key,serial"`
	Phones  []string `goisam:"phones,json"`
	Address Address  `goisam:"address,json"`
}
```

If you need to search inside a list, it is better to make it a
[separate table](06-relations.md).

### Common fields

The fields of an embedded struct count as if they were its own:

```go
type Audit struct {
	Created  time.Time `goisam:"created"`
	Modified time.Time `goisam:"modified"`
}

type Article struct {
	ID    int64  `goisam:"id,key,serial"`
	Title string `goisam:"title"`
	Audit
}
```

## Changing the struct later on

No migration is needed: `OpenStore` compares the struct with the table and adapts it,
in a single transaction. If anything fails, the table stays as it was.

| Change | What happens |
|---|---|
| Adding a field | Existing records have the zero value in it, or `nil` if it is a pointer |
| Adding, changing or removing an index | It is created, rebuilt or dropped |
| Making `unique` a field with repeated values | `ErrDuplicate`: the data has to be fixed first |
| Adding, changing or removing a `ref` | All the records are checked; if any does not comply, `ErrNoRef` |
| Removing a field | The data **is kept** in the table, and comes back if you add the field again. If it was `unique` or `ref`, [do it in two steps](#removing-a-unique-or-ref-field) |
| Changing the name in the tag | With [`was`](#renaming-a-field), the data is kept. Without it, it is like removing one and adding another: the new one is empty |
| Changing the size of a number (`int64` to `int8`) | The table opens and nothing in it changes. [The values are not checked](#changing-the-size-of-a-number) |
| Changing the type, whether it is a pointer, the primary key or `serial` | `ErrSchema` |

As missing fields are kept, an old program and a new one can work with the same file
without losing each other's data. But each of them, when it opens the table, sets its
own indexes and references.

### Renaming a field

If you only change the name in Go, there is nothing to do: the one that counts is the one in
the tag. To change the one in the tag, write the old one with `was`:

```go
type Contact struct {
	ID    int64  `goisam:"id,key,serial"`
	Email string `goisam:"email,index,was=mail"` // it used to be "mail"
}
```

When the table is opened, the field is renamed and keeps its data. It is instant, however
large the table is, and it also works for the primary key and for fields with `serial`,
`index` or `ref`.

- **`was` can stay there forever.** If the table already has the new name, it does nothing.
  That way, a backup or a file from long ago can still be opened.
- If it has had several names, put them all: `was=mail,was=address`.
- **If you have already opened the table without `was`**, there are two fields, and the new one
  is empty. `was` no longer helps: copy the values as in the next section.
- Update all the programs that use the file at the same time. An old one would not find the
  field, or would create it again, empty.

### Renaming a table

With [`OpenAll`](05-transactions.md#without-with-openall), write the old name with `was` in the
tag of the table:

```go
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients,was=customers"` // it used to be "customers"
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`
}
```

When it is opened, the table is renamed and keeps its records and indexes. It is instant, and
the `ref` of the other tables that refer to it change too.

- **Update the `ref` of the other structs** to the new name: `ref=clients`.
- As with fields, **`was` can stay there forever**, and it can be repeated.
- With `OpenStore` there is no `was`: rename it before opening it, with `tx.RenameTable` or with
  [`goisam rename`](07-file.md#the-goisam-tool):

```go
err := db.Update(func(tx *goisam.Tx) error {
	return tx.RenameTable("customers", "clients")
})
```

### Removing a unique or ref field

As the table keeps the field, it also keeps its conditions: the new records would all have the
same empty value there, and the second one would give `ErrDuplicate`; or `ErrNoRef`, with a
`ref`. First remove only the option and open the table once. Then you can remove the field.

If you have already removed it, put it back without the option, open the table and remove it
again. With a pointer it is not a problem: the value is `nil`.

### Changing the size of a number

The table only keeps whether a number is an integer, an unsigned integer or a float, not its
size. That is why you can change an `int8` to an `int64` without doing anything. The other way
round too, but `OpenStore` does not read all the records to see whether they fit: it is reading
one that does not that gives `ErrSchema`. The record is not lost: go back to the larger type and
it can be read again. A `float32` also rounds the values it reads.

A `time.Time` is kept as an integer, the microseconds since 1970. If you change an `int64` that
held seconds to `time.Time`, there is no error, but the dates come out wrong: move the data to a
new field.

The file also notes which fields are dates, so that the [tool](07-file.md#the-goisam-tool) and
other programs show them as such. `OpenStore` does it by itself, also in the files that already
existed.

### Moving data to a new field

To change the type of a field, add a new one, copy the values to it once and stop using the
old one:

```go
type Product struct {
	Code  string  `goisam:"code,key"`
	Price float64 `goisam:"price"` // the old one, in euros
	Cents int64   `goisam:"cents"` // the new one
}

products, err := goisam.OpenStore[Product](db, "products")
if err != nil {
	return err
}
_, err = products.Where(func(p *Product) bool { return p.Cents == 0 }).
	Update(func(p *Product) { p.Cents = int64(math.Round(p.Price * 100)) })
```

Next: [Saving and reading records](03-records.md).
