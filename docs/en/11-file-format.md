# 11. Architecture and file format

**English** · [Català](../ca/11-file-format.md) · [Español](../es/11-file-format.md)

How goisam works inside and what each byte of the file means. You do not need any of this to
use it: it is for anyone who is curious, who wants to read the file with another program, or
who wants to know what to expect from it. To modify the code, see also
[DESIGN.md](../../DESIGN.md).

## The layers

Each layer only knows the ones below it, and is a separate Go package, in `internal/` except for
`goisam`: they can change without notice, and cannot be imported from outside.

```text
goisam     Store, Query, Tables, Tx
  table      catalog, tables, indexes, references
    record     a record  <-> bytes
    keyenc     a key     <-> bytes that sort
    btree      sorted key -> value trees
      pager      pages, transactions, checksums
        file       data.db
```

| Package | What it does |
|---|---|
| `goisam` | Turns structs into records and back, and gives the queries and the transactions |
| `table` | Knows which tables there are, keeps their indexes up to date and checks `unique` and `ref` |
| `record` | Writes the values of a record as bytes |
| `keyenc` | Writes a key so that comparing its bytes gives the order of its values |
| `btree` | Keeps pairs of key and value sorted, in as many trees as needed |
| `pager` | Reads and writes pages, and makes each transaction all or nothing |

For example, `clients.Insert(&c)` does this:

- `goisam` takes the values from the struct, according to the tags.
- `table` checks that neither the primary key nor the `unique` values are repeated, and that the
  `ref` ones exist.
- `record` and `keyenc` turn the record and its keys into bytes.
- `btree` puts the record in the tree of the table, and one entry in that of each index.
- `pager` writes the modified pages and confirms the transaction.

## The file

It is a sequence of pages of the same size, 4096 bytes unless another one is chosen when
creating it: a power of 2 between 512 and 65536. Page `n` starts at byte `n × size`. This is the
file of the [example at the end](#a-real-file):

```text
page      0       1       2       3       4       5       6       7       8
       +-------+-------+-------+-------+-------+-------+-------+-------+-------+
       | meta  | meta  | (old) | (old) | free  | table | index |catalog| (free)|
       | tx 2  | tx 1  |       |       | list  |clients| name  |       |       |
       +-------+-------+-------+-------+-------+-------+-------+-------+-------+
offset 0       4096    8192    12288   16384   20480   24576   28672   32768   36864
```

| Kind of page | What it holds |
|---|---|
| Meta | Pages 0 and 1, always. Where everything starts |
| Leaf, interior and overflow | The trees: the catalog, the tables and the indexes |
| Free list | Which pages can be used again |

All numbers are **little-endian**, except in [keys](#keys). A page number takes 8 bytes, and 0
means “none”. All pages except the meta ones begin with a CRC-32C checksum (4 bytes) of the page
number, as a `u64`, followed by the rest of the page, and byte 4 says what kind of page it is.
They end with the number of the transaction that wrote them (`u64`). If the disk returns something
else, or a page says that it was written after the transaction that reads it, reading it gives
`ErrCorrupt`. In the files of version 3, the pages did not have the transaction at the end.

### Meta pages

| Byte | Field | Type | What it is |
|---|---|---|---|
| 0 | magic | 8 bytes | `GOISAM`, 0 and 1 |
| 8 | version | `u32` | Version of the format: 4 |
| 12 | page size | `u32` | |
| 16 | transaction | `u64` | Number of the last committed transaction |
| 24 | root | `u64` | First page of the catalog |
| 32 | free list | `u64` | First page of the free list |
| 40 | pages | `u64` | How many pages the file has |
| 48 | free | `u64` | Pages that can already be used again (informative) |
| 56 | pending | `u64` | Freed pages that cannot yet (informative) |
| 64 | list pages | `u64` | Pages that the free list takes (informative) |
| 72 | checksum | `u32` | CRC-32C of the previous 72 bytes |
| 76 | compat | `u64` | [Features](#features) that an older goisam can ignore |
| 84 | ro-compat | `u64` | Features with which an older goisam can only read |
| 92 | incompat | `u64` | Features without which the file cannot be read |
| 100 | application version | `u64` | For the program; goisam keeps it and does not use it |
| 108 | | 32 bytes | Zeros, for the future |
| 140 | checksum | `u32` | CRC-32C of bytes 76 to 139 |

There are two so that one is always good. Transaction `n` writes page `n % 2`, and when opening
the file, the valid one with the highest transaction number counts.

## How a transaction is saved

goisam **never modifies a page that is in use**. To change a record, it copies its leaf to a free
page, changes the copy, and does the same with the pages above it up to the root. The old ones
stay as they were. On commit:

- It writes the new pages and the free list, and waits for them to be on the disk (`fsync`).
- It writes the meta page that was not in use, which points to the new root, and waits again.

Writing the meta page is the moment when the transaction exists. If the power goes out before,
the other meta page still leads to the previous state, which is intact; if it goes out halfway
through, its checksum does not match and the other one is used. That is why there is no log,
nor any recovery when opening the file.

If several goroutines commit at the same time, these two steps are taken once for all of them, and with
[`SyncEvery`](07-file.md#syncevery), once for all the transactions since the last time. Meanwhile the file has their pages, but no meta page leads to them, so numbers of
transactions can be missing in it. The format is the same.

### Reading while somebody writes

Whoever reads keeps the meta page from the moment they started, and only follows pages from
that one. As nobody modifies them, they need no locks: they see the data as it was, even if there
are a thousand transactions in the meantime.

The pages that a transaction stops using are freed, but they are only used again when there is
no reader left from before that transaction. That is why a very long `View` makes the file grow.

### The free list

| Byte | Field | Type | What it is |
|---|---|---|---|
| 0 | checksum | `u32` | |
| 4 | kind | `u8` | 4 = free list |
| 5 | | 3 bytes | Reserved |
| 8 | next | `u64` | Next page of the list |
| 16 | groups | `u32` | How many groups there are on this page |
| 20 | | 4 bytes | Reserved |
| 24 | groups | | One after another |

Each group has the number of the transaction that freed the pages (`u64`), the bytes that follow
(`u32`), and the pages as ranges of consecutive pages: for each one, how many pages there are
between the end of the previous one and its start, and how many it has, both as `uvarint`. Thus
the thousands of pages that a big delete frees, which are usually consecutive, take a few bytes.
Transaction 0 means that they no longer have to wait for anybody.

## The trees

Everything is in B+trees: sorted pairs of key and value, where finding one means reading one page
for each level. With 25 million records there are usually 4 levels or so. There is one tree for
the catalog, one for each table and one for each index:

```text
meta.root -> catalog --+-> clients:  primary key -> record
                       |             index name  -> (nothing)
                       +-> invoices: primary key -> record
                                     index date  -> (nothing)
```

The values are only in the leaves. The interior pages say which page to go on to. A leaf does not
know which one is next to it: otherwise, copying one would force copying them all.

### Leaves and interior pages

```text
0        16                                                    4088 4096
+--------+-------+-------+-----  -----+--------+------+--------+----+
| header | slot0 | slot1 | -->    <-- | cell 1 | hole | cell 0 | tx |
+--------+-------+-------+-----  -----+--------+------+--------+----+
```

| Byte | Field | Type | What it is |
|---|---|---|---|
| 0 | checksum | `u32` | |
| 4 | kind | `u8` | 1 = leaf, 2 = interior |
| 5 | | `u8` | Reserved |
| 6 | cells | `u16` | How many there are |
| 8 | start | `u32` | Where the first byte of the cells is |
| 12 | in use | `u32` | Bytes of the cells, without the holes |
| 16 | slots | `u16` each | Where each cell is, in key order |
| 4088 | transaction | `u64` | The one that wrote the page. The cells end before it |

The cells are written from the end of the page towards the start, and the slots the other way
round. To sort them only the slots are moved. A deleted cell leaves a hole, which is recovered
when the space is needed.

| Cell | What it has |
|---|---|
| Leaf | Length of the key (`u16`), length of the value (`u16`), key and value |
| Interior | Page (`u64`), length of the key (`u16`) and key |

In an interior page, each cell leads to the keys equal to or greater than its own, up to that of
the next cell. The first key is always empty. They are not whole keys: just enough of the start
to tell one side from the other.

### Large values

If the key and the value take more than a quarter of a page plus 32 bytes (1056 bytes with pages
of 4096), the value goes to overflow pages. In the cell, the high bit of the length is 1, and in
place of the value there are its total length (`u32`) and the first page (`u64`).

| Byte | Field | Type | What it is |
|---|---|---|---|
| 0 | checksum | `u32` | |
| 4 | kind | `u8` | 3 = overflow |
| 5 | | 3 bytes | Reserved |
| 8 | next | `u64` | Next page of the same value |
| 16 | data | | Up to the transaction, at the end of the page |

## The catalog

It is the tree that the meta page points to. The key is the name of the table and the value is
its definition, in JSON. That of the example, with line breaks to make it readable, is:

```json
{
  "Name": "clients", "Version": 1,
  "Fields": [
    {"Name": "id", "Kind": 1, "Serial": true, "Added": 1},
    {"Name": "name", "Kind": 4, "Added": 1},
    {"Name": "city", "Kind": 4, "Nullable": true, "Added": 1}
  ],
  "Key": [{"Field": 0}],
  "Root": 5,
  "Indexes": [{"Name": "name", "Parts": [{"Field": 1, "Text": true}], "Root": 6}],
  "Serial": 2
}
```

| Field | What it is |
|---|---|
| `Version` | Goes up by 1 each time a field is added or removed |
| `Kind` | 1 = int64, 2 = uint64, 3 = float64, 4 = string, 5 = bytes, 6 = bool |
| `Added`, `Dropped` | From which version there is the field, and since when there no longer is |
| `Default` | Value for the records from before the field, written as a record |
| `Ref`, `Cascade` | The table it refers to, and whether it is deleted with it |
| `Time` | Whether an int64 is a date. It is only information: the values do not change |
| `Key`, `Parts` | Positions in `Fields`, with `Desc` and `Text` if they have them |
| `Root` | First page of the tree; 0 if it is empty |
| `Unique` | Whether the index does not allow repeated values |
| `Serial` | The last number assigned |

The options that are not set are left out. Removed fields are never
erased from the list. That way the old records can still be read, and adding a field does not
rewrite any of them.

## Records

The value in the tree of a table is the whole record, also with the fields of the primary key:

| Part | Size | What it is |
|---|---|---|
| version | 2 bytes | The `Version` of the table when it was written |
| nulls | 1 bit per field | 1 if it is NULL. Rounded up to whole bytes; field 0 is the lowest bit |
| fixed | 8 bytes or 1 | The int64, uint64, float64 (8 bytes) and bool (1) fields, in order |
| ends | 4 bytes each | Where each string or bytes field ends, counted from the start of the data |
| data | | The strings and the bytes, one after another |

The fields that were there in that version are read, in the order of `Fields`. A NULL also takes
up its place, so that the position of each field can be calculated without reading the others.

`Store` has some types of its own: a `time.Time` is an int64 with the microseconds since 1970, and
a `json` field is a string.

## Keys

The trees sort the keys by comparing their bytes, without knowing what they are. That is why each
type is written so that the order of the bytes is that of the values:

| Type | How it is written |
|---|---|
| uint64 | 8 bytes, big-endian |
| int64 | The same, with the sign bit flipped: that way the negative ones go first |
| float64 | Its IEEE bits, big-endian: if it is negative, all flipped; otherwise, only the sign |
| bool | One byte: 0 or 1 |
| string, bytes | The bytes as they are, and 0 1 at the end. A 0 inside is written 0 255 |

- **With several fields**, they are put one after another.
- **With `desc`**, all the bytes of the field are flipped.
- **If it can be NULL**, there is one byte before: 0 for NULL, which has nothing else, and 1 for the
  others.
- **With `text`**, the string is put in lower case and without accents before writing it.

In the tree of a table, the key is the primary key and the value is the record. In that of an
index, the key is the fields of the index followed by the primary key, and there is no value: to
read the record, it has to be looked up in the table. That way two records with the same city have
different entries.

## A real file

This program creates a file with two clients and prints some pieces of it:

```go
package main

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

type Client struct {
	ID   int64   `goisam:"id,key,serial"`
	Name string  `goisam:"name,index:text"`
	City *string `goisam:"city"`
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "format")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "data.db")
	db, err := goisam.Open(path, nil)
	if err != nil {
		return err
	}
	clients, err := goisam.OpenStore[Client](db, "clients")
	if err != nil {
		return err
	}
	vic := "Vic"
	if err := clients.Insert(&Client{Name: "Àngels", City: &vic}, &Client{Name: "Biel"}); err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		return err
	}

	file, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	page := func(n int) []byte { return file[n*4096 : (n+1)*4096] }
	cell := func(page []byte, i int) []byte { // cell i of a page: its slot says where it is
		at := binary.LittleEndian.Uint16(page[16+2*i:])
		key := binary.LittleEndian.Uint16(page[at:])
		value := binary.LittleEndian.Uint16(page[at+2:])
		return page[at : at+4+key+value]
	}
	fmt.Printf("meta\n%s", hex.Dump(page(0)[:144]))
	fmt.Printf("table, header and slots\n%s", hex.Dump(page(5)[:20]))
	fmt.Printf("table, record 2\n%s", hex.Dump(cell(page(5), 1)))
	fmt.Printf("index, first entry\n%s", hex.Dump(cell(page(6), 0)))
	return nil
}
```

```text
meta
00000000  47 4f 49 53 41 4d 00 01  04 00 00 00 00 10 00 00  |GOISAM..........|
00000010  02 00 00 00 00 00 00 00  07 00 00 00 00 00 00 00  |................|
00000020  04 00 00 00 00 00 00 00  09 00 00 00 00 00 00 00  |................|
00000030  02 00 00 00 00 00 00 00  01 00 00 00 00 00 00 00  |................|
00000040  01 00 00 00 00 00 00 00  a7 b9 4a 18 00 00 00 00  |..........J.....|
00000050  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
00000060  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
00000070  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
00000080  00 00 00 00 00 00 00 00  00 00 00 00 67 eb c8 03  |............g...|
table, header and slots
00000000  7b 98 cd 14 01 00 02 00  ac 0f 00 00 4c 00 00 00  |{...........L...|
00000010  cf 0f ac 0f                                       |....|
table, record 2
00000000  08 00 17 00 80 00 00 00  00 00 00 02 01 00 04 02  |................|
00000010  00 00 00 00 00 00 00 04  00 00 00 04 00 00 00 42  |...............B|
00000020  69 65 6c                                          |iel|
index, first entry
00000000  10 00 00 00 61 6e 67 65  6c 73 00 01 80 00 00 00  |....angels......|
00000010  00 00 00 01                                       |....|
```

In the **meta page** you can read the magic, version 4, pages of 4096 bytes (`00 10 00 00`),
transaction 2, the root of the catalog on page 7, the free list on page 4, and 9 pages in all. It
took two transactions: creating the table and inserting. After the first checksum, the features
are all zero, and the last 4 bytes are their checksum.

**Page 5** is a leaf (`01`) with two cells, which start at `0fac`. The slots say that the first one,
Àngels, is at `0fcf`, and the second one, Biel, at `0fac`.

The cell of **record 2** has a key of 8 bytes and a value of 23. They are:

| Bytes | What they are |
|---|---|
| `80 00 00 00 00 00 00 02` | The key: 2, with the sign bit flipped |
| `01 00` | Version 1 of the table |
| `04` | NULL in field 2, the city |
| `02 00 00 00 00 00 00 00` | The ID |
| `04 00 00 00` and `04 00 00 00` | The name ends at 4, and the city, which is empty, too |
| `42 69 65 6c` | `Biel` |

The **index entry** has a key of 16 bytes and no value: `angels`, simplified because the index is
`text`, with 0 1 at the end, and the primary key, 1.

## Shared mode

With `Options.Shared` there is another file, with `-readers` at the end of the name. It holds no
data, only who is reading:

| Byte | Field | Type | What it is |
|---|---|---|---|
| 0 | magic | 8 bytes | `GOISAMR` and 1 |
| 8 | slots | `u64` each | One for each process: its oldest transaction plus 1, or 0 if it is not reading |

Each process keeps its slot locked. If it dies, the system releases the lock, and the others know
that it no longer counts.

## What to expect from the format

- **It may change until version 1.0**, but not after: see [below](#versions-of-the-format).
- **It is the same on all systems**: a file can be copied from Linux to Windows or from a 64-bit
  machine to a 32-bit one.
- **It is not encrypted.** As the example shows, the texts can be read as they are.
- **What is deleted is not wiped.** It may stay in the file until that space is used again. A copy
  made with `goisam compact` does not have the deleted records.
- **Do not write to the file with another program.** For reading it, it has to be closed, or a copy
  made with `goisam compact`. A backup is this same file compressed with gzip.

### Versions of the format

The number in the meta pages is the version of the format, and has nothing to do with that of
goisam: 0.9.0 to 0.13 write version 3, and 0.14 version 4. `goisam check` shows it, and
`db.Stats().Format` gives it.

- **From goisam 1.0 on, every 1.x will open the files of 1.0 and of the 1.x before it.** An
  older goisam may not be able to open those of a newer one.
- **Opening a file never converts it** to another version, so the programs that already used it
  can go on doing so.
- If goisam does not know the version of a file, `Open` gives `ErrVersion` and does not touch it.
  If the number is higher than its own, goisam has to be updated.
- A file of the previous version, 3, is converted to a new file with
  [`Upgrade`](12-reference.md#upgrade) or `goisam upgrade`. `Restore` and `goisam recover` also
  take backups and files of version 3, and make them of version 4.

```
goisam upgrade old.db new.db
```

For older versions, the data is taken out with the tool of the old goisam, and put in with the
new one:

```
old-goisam dump data.db > data.json
goisam load new.db data.json
```

### Features

What a goisam adds to the format from version 4 on goes, when it can, in a bit of the features of
the meta page, and not in a new version. An older goisam that finds a bit that it does not know:

- in **incompat**, refuses the file with `ErrVersion`;
- in **ro-compat**, opens it only with `ReadOnly`, and otherwise gives `ErrVersion`;
- in **compat**, ignores it, and keeps it when it writes.

Thus a novelty that only some files use does not make the others unreadable for the older goisams.
For now there is no feature: all the bits are zero.

Next: [Reference](12-reference.md).
