# Botiga

Un programa d'exemple de [goisam](../../README.md): una web petita per portar clients
i factures, sense cap altra dependència.

```
go run ./examples/botiga
```

I obriu <http://127.0.0.1:8080>. Les dades queden a `botiga.db`; amb `-db` i `-addr`
es canvien el fitxer i l'adreça. No té usuaris ni contrasenyes: no el poseu a
internet tal com és.

Amb `-copies carpeta` en fa una còpia de seguretat en engegar i una cada dia. La
carpeta ha d'existir.

| Fitxer | Què hi ha |
|---|---|
| [botiga.go](botiga.go) | Les taules i les regles. No sap res de la web |
| [web.go](web.go) | Les pàgines i els formularis |
| [main.go](main.go) | Obrir, engegar i aturar sense perdre res |
| [botiga_test.go](botiga_test.go) | Les proves, amb un fitxer temporal per a cadascuna |

## Què val la pena mirar

| Per fer això | Es fa servir | On |
|---|---|---|
| Cercar un client pel començament del nom, sense accents | `index:text` i `Prefix` | `clients` |
| No repetir correus, però deixar-ne de buits | `*string` amb `unique:text` | `Client` |
| Avisar del que està mal omplert | `Validate` i un tipus d'error propi (`Avis`) | `desaClient` |
| Saber quin camp és repetit | `goisam.ConflictError` | `desaClient` |
| Desar la factura i les línies, o res | `Update` | `Facturar` |
| No esborrar un client que té factures | `ref` i `ErrInUse` | `clientEsborrar` |
| Esborrar les línies amb la factura | `ref=factures:cascade` | `Linia` |
| Les factures d'un client, de més nova a més antiga | Un índex de dos camps | `client_data` |
| Fer còpies de seguretat amb la web en marxa | `Backup` | `ferCopies` |
| Els clients amb més facturació | `GroupBy` | `MillorsClients` |
| Passar pàgines | `After` amb la data i l'ID | `UltimesFactures` |
