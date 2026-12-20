# Guía de goisam

[English](../en/README.md) · [Català](../ca/README.md) · **Español**

goisam es una base de datos embebida para Go: tablas con índices y transacciones
en un solo fichero, sin servidor ni dependencias.

Si es la primera vez, empieza por [Primeros pasos](01-first-steps.md) y sigue el
orden. Cada página se puede leer por separado.

| Página | Qué encontrarás |
|---|---|
| [1. Primeros pasos](01-first-steps.md) | Instalarlo y un primer programa completo |
| [2. Estructuras y tags](02-structs.md) | Claves, índices, tipos, `nil`, JSON y qué pasa al cambiar la estructura |
| [3. Guardar y leer registros](03-records.md) | `Insert`, `Get`, `Update`, `Modify`, `Upsert`, `Delete`, y validar con `Validate` |
| [4. Consultas](04-queries.md) | Buscar por índice, por rango, filtrar, ordenar, modificar y borrar en bloque |
| [5. Transacciones](05-transactions.md) | Agrupar operaciones, `OpenAll`, goroutines y qué es `With` |
| [6. Relacionar tablas](06-relations.md) | Referencias entre tablas, y un ejemplo entero con clientes, facturas y líneas |
| [7. El fichero](07-file.md) | Opciones, varios procesos, copias, velocidad y la herramienta `goisam` |
| [8. Errores y límites](08-errors.md) | Todos los errores, qué quieren decir y qué hacer |
| [9. Recetas](09-recipes.md) | Paginación, búsqueda por prefijo, tests, servidor web... |
| [10. Tablas sin estructuras](10-dynamic-tables.md) | `CreateTable`, `Table` y `Cursor` |
| [11. Arquitectura y formato del fichero](11-file-format.md) | Las capas, cómo se guarda una transacción y qué es cada byte |
| [12. Referencia](12-reference.md) | Todas las funciones, cada una con un ejemplo |

Para verlo todo junto en un programa de verdad, mira
[examples/shop](../../examples/shop/README.es.md): una web de clientes y facturas.

En los fragmentos de código, `db` es una base de datos abierta, `clients` un
`*goisam.Store[Client]`, y se da por importado el paquete
`github.com/jncss/goisam`. `Client` es la estructura de la página
[Estructuras y tags](02-structs.md). El código es el mismo en todos los idiomas de la guía:
nombres en inglés, y los comentarios traducidos.
