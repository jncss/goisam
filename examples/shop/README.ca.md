# Botiga

[English](README.md) · **Català** · [Español](README.es.md)

Un programa d'exemple de [goisam](../../README.ca.md): una web petita per portar clients
i factures, sense cap altra dependència.

```
go run ./examples/shop
```

I obriu <http://127.0.0.1:8080>. Les dades queden a `shop.db`; amb `-db` i `-addr`
es canvien el fitxer i l'adreça. No té usuaris ni contrasenyes: no el poseu a
internet tal com és.

Amb `-backups carpeta` en fa una còpia de seguretat en engegar i una cada dia. La
carpeta ha d'existir.

| Fitxer | Què hi ha |
|---|---|
| [shop.go](shop.go) | Les taules i les regles. No sap res de la web |
| [web.go](web.go) | Les pàgines i els formularis |
| [main.go](main.go) | Obrir, engegar i aturar sense perdre res |
| [shop_test.go](shop_test.go) | Les proves, amb un fitxer temporal per a cadascuna |

## Què val la pena mirar

| Per fer això | Es fa servir | On |
|---|---|---|
| Cercar un client pel començament del nom, sense accents | `index:text` i `Prefix` | `clients` |
| No repetir correus, però deixar-ne de buits | `*string` amb `unique:text` | `Client` |
| Avisar del que està mal omplert | `Validate` i un tipus d'error propi (`Notice`) | `saveClient` |
| Saber quin camp és repetit | `goisam.ConflictError` | `saveClient` |
| Canviar un client sense perdre el que el formulari no té | `Modify` | `editClient` |
| Desar la factura i les línies, o res | `Update` | `Bill` |
| No esborrar un client que té factures | `ref` i `ErrInUse` | `deleteClient` |
| Esborrar les línies amb la factura | `ref=invoices:cascade` | `Line` |
| Les factures d'un client, de més nova a més antiga | Un índex de dos camps | `client_date` |
| Fer còpies de seguretat amb la web en marxa | `Backup` | `makeBackups` |
| Els clients amb més facturació | `GroupBy` | `TopClients` |
| Llistar les factures amb el nom del client | `Join` | `LatestInvoices` |
| Passar pàgines | `AfterRecord` | `LatestInvoices` |
