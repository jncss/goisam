# goisam guide

**English** · [Català](../ca/README.md) · [Español](../es/README.md)

goisam is an embedded database for Go: tables with indexes and transactions in a
single file, without a server or dependencies.

If this is your first time, start with [First steps](01-first-steps.md) and follow
the order. Each page can also be read on its own.

| Page | What you will find |
|---|---|
| [1. First steps](01-first-steps.md) | Installing it and a first complete program |
| [2. Structs and tags](02-structs.md) | Keys, indexes, types, `nil`, JSON and what happens when the struct changes |
| [3. Saving and reading records](03-records.md) | `Insert`, `Get`, `Update`, `Modify`, `Upsert`, `Delete`, and validating with `Validate` |
| [4. Queries](04-queries.md) | Searching by index, by range, filtering, sorting, modifying and deleting in bulk |
| [5. Transactions](05-transactions.md) | Grouping operations, `OpenAll`, goroutines and what `With` is |
| [6. Relating tables](06-relations.md) | References between tables, and a full example with clients, invoices and lines |
| [7. The file](07-file.md) | Options, several processes, backups, speed and the `goisam` tool |
| [8. Errors and limits](08-errors.md) | All the errors, what they mean and what to do about them |
| [9. Recipes](09-recipes.md) | Pagination, prefix search, tests, web server... |
| [10. Tables without structs](10-dynamic-tables.md) | `CreateTable`, `Table` and `Cursor` |
| [11. Architecture and file format](11-file-format.md) | The layers, how a transaction is saved and what each byte is |
| [12. Reference](12-reference.md) | All the functions, each one with an example |

To see it all together in a real program, look at
[examples/shop](../../examples/shop/README.md): a web for clients and invoices.

In the code fragments, `db` is an open database, `clients` is a
`*goisam.Store[Client]`, and the package `github.com/jncss/goisam` is assumed to be
imported. `Client` is the struct from the page
[Structs and tags](02-structs.md).
