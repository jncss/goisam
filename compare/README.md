# Comparison with other databases

The same operations with goisam, [bbolt](https://github.com/etcd-io/bbolt) and SQLite, the latter
both [in C](https://github.com/mattn/go-sqlite3) and [translated to Go](https://gitlab.com/cznic/sqlite).
It is a module of its own: goisam still has no dependencies.

```sh
cd compare
go run . -dir $HOME             # 200,000 records, the median of three rounds
go run . -dir $HOME -n 2000000 -rounds 1
```

`-dir` must be on the disk to measure: `/tmp` is usually memory. It needs a C compiler.

## Results

December 2026, AMD Ryzen 9 7900, NVMe SSD with btrfs, Go 1.27. Per second: records when inserting or
reading them all, and operations in the rest. Except the size, more is better. With 200,000 records:

| Operation | goisam | bbolt | SQLite (C) | SQLite (Go) |
|---|---:|---:|---:|---:|
| Insert, 1 per commit | 130 | 140 | 250 | 240 |
| Insert, 100 per commit | 11,000 | 11,000 | 19,000 | 20,000 |
| Insert, 1 per commit, 8 goroutines | 470 | 130 | 190 | 200 |
| Insert, 10,000 per commit | 240,000 | 200,000 | 260,000 | 220,000 |
| Get by key, at random | 590,000 | 1,200,000 | 220,000 | 190,000 |
| The same, 8 goroutines | 1,600,000 | 1,700,000 | 870,000 | 590,000 |
| The 10 of a client, with the index | 96,000 | 240,000 | 50,000 | 85,000 |
| Read all the records | 4,600,000 | 32,000,000 | 2,300,000 | 3,900,000 |
| Modify one, with its commit | 130 | 120 | 240 | 240 |
| Size of the file | 33 MB | 71 MB | 20 MB | 20 MB |

With 8 goroutines inserting at once, goisam makes several commits reach the disk together, and goes
more than three times faster than with one. In the others each commit waits for the disk on its own, one
after the other. With 32 goroutines goisam gets to between 1,700 and 1,900 per second.

With 2 million, in a single round, before the test with 8 writers existed:

| Operation | goisam | bbolt | SQLite (C) | SQLite (Go) |
|---|---:|---:|---:|---:|
| Insert, 1 per commit | 110 | 85 | 160 | 400 |
| Insert, 100 per commit | 11,000 | 7,900 | 14,000 | 32,000 |
| Insert, 10,000 per commit | 64,000 | 49,000 | 54,000 | 53,000 |
| Get by key, at random | 170,000 | 21,000 | 210,000 | 180,000 |
| The same, 8 goroutines | 940,000 | 840,000 | 860,000 | 570,000 |
| The 10 of a client, with the index | 34,000 | 17,000 | 42,000 | 41,000 |
| Read all the records | 3,900,000 | 26,000,000 | 2,100,000 | 3,700,000 |
| Modify one, with its commit | 69 | 76 | 390 | 170 |
| Size of the file | 290 MB | 490 MB | 170 MB | 170 MB |

The figures of the commits depend above all on the disk, and they change a lot from one run to another:
on this machine the same database has given from 75 to 370 commits per second within a few minutes.
Those of reading change much less when the file is already in the memory of the operating system.

With 200,000 records, the file of goisam fits almost whole in the 32 MB of memory that it uses by
default. That helps it: SQLite uses 2 MB if it is not told otherwise. With 2 million, none has that
advantage. The first `Get` of bbolt with 2 million is low because it had to read the file from the disk.

## What is compared

- The record is an invoice with an ID, a client, a date, a total and a text of some 35 bytes. There is
  an index on the client.
- All of them wait for the disk at each commit. SQLite uses the WAL with `synchronous=FULL`, and
  everything else is left as it comes.
- All of them return the same: whole Go structs. Every answer is checked.
- **They do not do the same for you.** In bbolt, the encoding of the records and the index are written
  by hand ([bolt.go](bolt.go)), and nobody checks that they agree. SQLite has SQL, and a process of
  any language can open its file.
- bbolt reads through a memory map, without copying or checking the pages. goisam and SQLite have
  their own cache, and goisam checks the checksum of each page that it reads from the disk.
