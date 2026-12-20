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
| Insert, 1 per commit | 140 | 380 | 290 | 290 |
| Insert, 100 per commit | 12,000 | 24,000 | 23,000 | 24,000 |
| Insert, 10,000 per commit | 270,000 | 290,000 | 290,000 | 240,000 |
| Get by key, at random | 370,000 | 1,300,000 | 230,000 | 200,000 |
| The same, 8 goroutines | 760,000 | 1,600,000 | 960,000 | 700,000 |
| The 10 of a client, with the index | 45,000 | 260,000 | 52,000 | 86,000 |
| Read all the records | 3,500,000 | 33,000,000 | 2,200,000 | 4,200,000 |
| Modify one, with its commit | 130 | 170 | 280 | 270 |
| Size of the file | 33 MB | 71 MB | 20 MB | 20 MB |

With 2 million, in a single round:

| Operation | goisam | bbolt | SQLite (C) | SQLite (Go) |
|---|---:|---:|---:|---:|
| Insert, 1 per commit | 130 | 370 | 270 | 190 |
| Insert, 100 per commit | 15,000 | 24,000 | 20,000 | 16,000 |
| Insert, 10,000 per commit | 67,000 | 60,000 | 56,000 | 55,000 |
| Get by key, at random | 260,000 | 860,000 | 210,000 | 180,000 |
| The same, 8 goroutines | 400,000 | 1,300,000 | 810,000 | 570,000 |
| The 10 of a client, with the index | 31,000 | 130,000 | 42,000 | 42,000 |
| Read all the records | 3,300,000 | 28,000,000 | 2,100,000 | 3,900,000 |
| Modify one, with its commit | 130 | 140 | 170 | 200 |
| Size of the file | 290 MB | 490 MB | 170 MB | 170 MB |

The figures of the commits depend above all on the disk, and they change a lot from one run to another:
on this machine the same database has given from 75 to 370 commits per second within a few minutes.
Those of reading change much less when the file is already in the memory of the operating system.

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
