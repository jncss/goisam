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
| Insert, 1 per commit | 360 | 360 | 720 | 700 |
| Insert, 100 per commit | 25,000 | 25,000 | 52,000 | 51,000 |
| Insert, 10,000 per commit | 340,000 | 310,000 | 350,000 | 280,000 |
| Get by key, at random | 380,000 | 1,300,000 | 230,000 | 200,000 |
| The same, 8 goroutines | 1,300,000 | 1,800,000 | 910,000 | 670,000 |
| The 10 of a client, with the index | 46,000 | 260,000 | 52,000 | 87,000 |
| Read all the records | 4,000,000 | 34,000,000 | 2,300,000 | 4,200,000 |
| Modify one, with its commit | 310 | 350 | 710 | 700 |
| Size of the file | 33 MB | 71 MB | 20 MB | 20 MB |

With 2 million, in a single round:

| Operation | goisam | bbolt | SQLite (C) | SQLite (Go) |
|---|---:|---:|---:|---:|
| Insert, 1 per commit | 190 | 130 | 260 | 300 |
| Insert, 100 per commit | 15,000 | 11,000 | 22,000 | 23,000 |
| Insert, 10,000 per commit | 66,000 | 60,000 | 57,000 | 56,000 |
| Get by key, at random | 270,000 | 830,000 | 210,000 | 180,000 |
| The same, 8 goroutines | 880,000 | 1,500,000 | 920,000 | 610,000 |
| The 10 of a client, with the index | 31,000 | 130,000 | 42,000 | 40,000 |
| Read all the records | 3,900,000 | 28,000,000 | 2,200,000 | 3,800,000 |
| Modify one, with its commit | 100 | 87 | 260 | 280 |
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
