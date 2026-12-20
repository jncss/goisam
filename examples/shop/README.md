# Shop

**English** · [Català](README.ca.md) · [Español](README.es.md)

An example program for [goisam](../../README.md): a small web to manage clients and
invoices, without any other dependency.

```
go run ./examples/shop
```

Then open <http://127.0.0.1:8080>. The data is kept in `shop.db`; `-db` and `-addr`
change the file and the address. It has no users or passwords: do not put it on the
internet as it is.

With `-backups folder` it makes a backup when it starts and another one every day. The
folder must exist.

| File | What is in it |
|---|---|
| [shop.go](shop.go) | The tables and the rules. It knows nothing about the web |
| [web.go](web.go) | The pages and the forms |
| [main.go](main.go) | Opening, starting and stopping without losing anything |
| [shop_test.go](shop_test.go) | The tests, with a temporary file for each one |

## What is worth looking at

| To do this | It uses | Where |
|---|---|---|
| Find a client by the beginning of the name, ignoring accents | `index:text` and `Prefix` | `clients` |
| Not repeat emails, but allow empty ones | `*string` with `unique:text` | `Client` |
| Report what is filled in wrong | `Validate` and its own error type (`Notice`) | `saveClient` |
| Know which field is repeated | `goisam.ConflictError` | `saveClient` |
| Change a client without losing what the form does not have | `Modify` | `editClient` |
| Save the invoice and its lines, or nothing | `Update` | `Bill` |
| Not delete a client who has invoices | `ref` and `ErrInUse` | `deleteClient` |
| Delete the lines with the invoice | `ref=invoices:cascade` | `Line` |
| The invoices of a client, from newest to oldest | An index on two fields | `client_date` |
| Make backups while the web is running | `Backup` | `makeBackups` |
| The clients who have been billed the most | `GroupBy` | `TopClients` |
| List the invoices with the name of the client | `Join` | `LatestInvoices` |
| Turn pages | `AfterRecord` | `LatestInvoices` |
