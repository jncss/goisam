# Tienda

[English](README.md) · [Català](README.ca.md) · **Español**

Un programa de ejemplo de [goisam](../../README.es.md): una web pequeña para llevar clientes
y facturas, sin ninguna otra dependencia.

```
go run ./examples/shop
```

Y abre <http://127.0.0.1:8080>. Los datos quedan en `shop.db`; con `-db` y `-addr`
se cambian el fichero y la dirección. No tiene usuarios ni contraseñas: no lo pongas en
internet tal como está.

Con `-backups carpeta` hace una copia de seguridad al arrancar y una cada día. La
carpeta tiene que existir.

| Fichero | Qué hay |
|---|---|
| [shop.go](shop.go) | Las tablas y las reglas. No sabe nada de la web |
| [web.go](web.go) | Las páginas y los formularios |
| [main.go](main.go) | Abrir, arrancar y parar sin perder nada |
| [shop_test.go](shop_test.go) | Las pruebas, con un fichero temporal para cada una |

## Qué vale la pena mirar

| Para hacer esto | Se usa | Dónde |
|---|---|---|
| Buscar un cliente por el principio del nombre, sin acentos | `index:text` y `Prefix` | `clients` |
| No repetir correos, pero dejar algunos vacíos | `*string` con `unique:text` | `Client` |
| Avisar de lo que está mal rellenado | `Validate` y un tipo de error propio (`Notice`) | `saveClient` |
| Saber qué campo está repetido | `goisam.ConflictError` | `saveClient` |
| Cambiar un cliente sin perder lo que el formulario no tiene | `Modify` | `editClient` |
| Guardar la factura y las líneas, o nada | `Update` | `Bill` |
| No borrar un cliente que tiene facturas | `ref` y `ErrInUse` | `deleteClient` |
| Borrar las líneas con la factura | `ref=invoices:cascade` | `Line` |
| Las facturas de un cliente, de más nueva a más antigua | Un índice de dos campos | `client_date` |
| Hacer copias de seguridad con la web en marcha | `Backup` | `makeBackups` |
| Los clientes con más facturación | `GroupBy` | `TopClients` |
| Listar las facturas con el nombre del cliente | `Join` | `LatestInvoices` |
| Pasar páginas | `AfterRecord` | `LatestInvoices` |
