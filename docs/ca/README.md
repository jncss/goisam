# Guia de goisam

[English](../en/README.md) · **Català** · [Español](../es/README.md)

goisam és una base de dades embeguda per a Go: taules amb índexs i transaccions
en un sol fitxer, sense servidor ni dependències.

Si és el primer cop, comenceu per [Primers passos](01-first-steps.md) i seguiu
l'ordre. Cada pàgina es pot llegir sola.

| Pàgina | Què hi trobareu |
|---|---|
| [1. Primers passos](01-first-steps.md) | Instal·lar-lo i un primer programa complet |
| [2. Estructures i tags](02-structs.md) | Claus, índexs, tipus, `nil`, JSON i què passa en canviar l'estructura |
| [3. Desar i llegir registres](03-records.md) | `Insert`, `Get`, `Update`, `Modify`, `Upsert`, `Delete`, i validar amb `Validate` |
| [4. Consultes](04-queries.md) | Cercar per índex, per rang, filtrar, ordenar, modificar i esborrar en bloc |
| [5. Transaccions](05-transactions.md) | Agrupar operacions, `OpenAll`, goroutines i què és `With` |
| [6. Relacionar taules](06-relations.md) | Referències entre taules, i un exemple sencer amb clients, factures i línies |
| [7. El fitxer](07-file.md) | Opcions, diversos processos, còpies, velocitat i l'eina `goisam` |
| [8. Errors i límits](08-errors.md) | Tots els errors, què volen dir i què fer-hi |
| [9. Receptes](09-recipes.md) | Paginació, cerca per prefix, tests, servidor web... |
| [10. Taules sense estructures](10-dynamic-tables.md) | `CreateTable`, `Table` i `Cursor` |
| [11. Arquitectura i format del fitxer](11-file-format.md) | Les capes, com es desa una transacció i què és cada byte |
| [12. Referència](12-reference.md) | Totes les funcions, cadascuna amb un exemple |

Per veure-ho tot junt en un programa de debò, mireu
[examples/shop](../../examples/shop/README.ca.md): una web de clients i factures.

Als fragments de codi, `db` és una base de dades oberta, `clients` un
`*goisam.Store[Client]`, i es dona per importat el paquet
`github.com/jncss/goisam`. `Client` és l'estructura de la pàgina
[Estructures i tags](02-structs.md). El codi és el mateix en tots els idiomes de la guia:
noms en anglès, i els comentaris traduïts.
