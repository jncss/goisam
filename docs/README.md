# Guia de goisam

goisam és una base de dades embeguda per a Go: taules amb índexs i transaccions
en un sol fitxer, sense servidor ni dependències.

Si és el primer cop, comenceu per [Primers passos](01-primers-passos.md) i seguiu
l'ordre. Cada pàgina es pot llegir sola.

| Pàgina | Què hi trobareu |
|---|---|
| [1. Primers passos](01-primers-passos.md) | Instal·lar-lo i un primer programa complet |
| [2. Estructures i tags](02-estructures.md) | Claus, índexs, tipus, `nil`, JSON i què passa en canviar l'estructura |
| [3. Desar i llegir registres](03-registres.md) | `Insert`, `Get`, `Update`, `Upsert`, `Delete`, i validar amb `Validate` |
| [4. Consultes](04-consultes.md) | Cercar per índex, per rang, filtrar, ordenar, modificar i esborrar en bloc |
| [5. Transaccions](05-transaccions.md) | Agrupar operacions, `OpenAll`, goroutines i què és `With` |
| [6. Relacionar taules](06-relacions.md) | Referències entre taules, i un exemple sencer amb clients, factures i línies |
| [7. El fitxer](07-fitxer.md) | Opcions, diversos processos, còpies, velocitat i l'eina `goisam` |
| [8. Errors i límits](08-errors.md) | Tots els errors, què volen dir i què fer-hi |
| [9. Receptes](09-receptes.md) | Paginació, cerca per prefix, tests, servidor web... |
| [10. Taules sense estructures](10-taules-dinamiques.md) | `CreateTable`, `Table` i `Cursor` |

Per veure-ho tot junt en un programa de debò, mireu
[examples/botiga](../examples/botiga/README.md): una web de clients i factures.

Als fragments de codi, `db` és una base de dades oberta, `clients` un
`*goisam.Store[Client]`, i es dona per importat el paquet
`github.com/jncss/goisam`. `Client` és l'estructura de la pàgina
[Estructures i tags](02-estructures.md).
