# Comparison with other databases

The same operations with goisam, [bbolt](https://github.com/etcd-io/bbolt) and SQLite, the latter
both [in C](https://github.com/mattn/go-sqlite3) and [translated to Go](https://gitlab.com/cznic/sqlite).
It is a module of its own: goisam still has no dependencies.

```sh
cd compare
go run . -dir $HOME             # 200,000 records, the median of three rounds
go run . -dir $HOME -n 2000000 -rounds 1
```

`-dir` must be on the disk to measure: `/tmp` is usually memory. It needs a C compiler and a more
recent Go than goisam does.

## Results

December 2026, AMD Ryzen 9 7900, NVMe SSD with btrfs, Go 1.27. Per second: records when inserting or
reading them all, and operations in the rest. Except the size, more is better. With 200,000 records:

| Operation | goisam | bbolt | SQLite (C) | SQLite (Go) |
|---|---:|---:|---:|---:|
| Insert, 1 per commit | 210 | 220 | 410 | 450 |
| Insert, 100 per commit | 17,000 | 16,000 | 33,000 | 32,000 |
| Insert, 10,000 per commit | 280,000 | 250,000 | 310,000 | 260,000 |
| Get by key, at random | 150,000 | 1,300,000 | 230,000 | 190,000 |
| The same, 8 goroutines | 450,000 | 1,700,000 | 930,000 | 650,000 |
| The 10 of a client, with the index | 37,000 | 260,000 | 51,000 | 87,000 |
| Read all the records | 3,200,000 | 34,000,000 | 2,200,000 | 4,100,000 |
| Modify one, with its commit | 190 | 210 | 400 | 420 |
| Size of the file | 33 MB | 71 MB | 20 MB | 20 MB |

With 2 million, in a single round. The low figure of bbolt in the first `Get` is because it is the first
one to read the file through its memory map:

| Operation | goisam | bbolt | SQLite (C) | SQLite (Go) |
|---|---:|---:|---:|---:|
| Insert, 1 per commit | 210 | 210 | 230 | 280 |
| Insert, 100 per commit | 15,000 | 16,000 | 20,000 | 22,000 |
| Insert, 10,000 per commit | 71,000 | 61,000 | 55,000 | 54,000 |
| Get by key, at random | 120,000 | 85,000 | 210,000 | 180,000 |
| The same, 8 goroutines | 290,000 | 1,100,000 | 850,000 | 620,000 |
| The 10 of a client, with the index | 27,000 | 110,000 | 42,000 | 40,000 |
| Read all the records | 3,200,000 | 27,000,000 | 2,200,000 | 3,900,000 |
| Modify one, with its commit | 160 | 130 | 250 | 290 |
| Size of the file | 290 MB | 490 MB | 170 MB | 170 MB |

The figures of the commits depend above all on the disk, and change quite a lot from one run to
another: differences of less than double in them mean little.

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
