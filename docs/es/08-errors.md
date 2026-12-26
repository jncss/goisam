# 8. Errores y límites

[English](../en/08-errors.md) · [Català](../ca/08-errors.md) · **Español**

Los errores se comprueban con `errors.Is`, nunca con `==`, porque suelen llevar más
detalles:

```go
_, err := clients.Get(7)
switch {
case err == nil:
	// está
case errors.Is(err, goisam.ErrNotFound):
	// no está
default:
	return err
}
```

## Los que encontrarás cada día

| Error | Quiere decir |
|---|---|
| `ErrNotFound` | No hay ningún registro con esa clave, o `First` no ha encontrado nada |
| `ErrDuplicate` | La clave primaria o un valor `unique` ya existen |
| `ErrNoRef` | Un campo [`ref`](06-relations.md#referencias) dice un registro que no existe |
| `ErrInUse` | No se puede borrar: otros registros le hacen referencia sin [`cascade`](06-relations.md#borrar-en-cascada) |
| `ErrInvalid` | El [`Validate`](03-records.md#validar-antes-de-guardar) del registro ha devuelto un error |
| `ErrBusy` | Se ha esperado demasiado para escribir |
| `ErrLocked` | Otro proceso tiene el fichero abierto |

Si sale `ErrBusy`, hay algún `Update` muy largo. Si sale siempre en el mismo sitio,
quizá un `Update` espera a otra goroutine que también quiere escribir.

### Saber qué ha fallado

`ErrDuplicate`, `ErrNoRef` y `ErrInUse` llevan un `*goisam.ConflictError`, que se obtiene con
`errors.As`:

```go
err := invoices.Insert(&Invoice{ClientID: 99})
var c *goisam.ConflictError
if errors.As(err, &c) {
	fmt.Println(c.Err, c.Table, c.Fields, c.Values)
}
```

| Campo | `ErrDuplicate` | `ErrNoRef` y `ErrInUse` |
|---|---|---|
| `Table` | La tabla donde se guardaba | La tabla que tiene el campo `ref` |
| `Fields` | Los campos repetidos | El campo `ref` |
| `Values` | Los valores repetidos | La clave que no existe, o que todavía se usa |
| `Index` | El índice, o `""` si es la clave primaria | `""` |
| `Ref` | `""` | La otra tabla |

Los nombres son los de los tags, no los de Go. Si no se puede borrar un cliente porque tiene
facturas, por ejemplo, `Table` es `invoices`, `Fields` es `[client]` y `Ref` es
`clients`.

El texto del error también lleva los valores. Tenlo en cuenta si lo guardas en un
registro y son datos personales.

## Errores del programa

Salen enseguida, la primera vez que se ejecuta aquel código:

| Error | Quiere decir |
|---|---|
| `ErrSchema` | Un tag está mal escrito, la estructura no encaja con la tabla que hay, o el campo que se da a `Join` no tiene `ref` a la otra |
| `ErrNeedWith` | Dentro de un `Update` falta un [`With(tx)`](05-transactions.md#usa-siempre-with), o la `tx` es de otro fichero, o las dos tablas de un `Join` no están en la misma, o se ha llamado a `Update` o `Close` dentro. Volver a intentarlo no sirve de nada |
| `ErrNoIndex` | `By`, o el [tag de una consulta](05-transactions.md#un-campo-para-cada-índice) de `OpenAll`, con un índice que no existe |
| `ErrKeyType` | Se busca un valor de un tipo que no es el del campo |
| `ErrBadRow` | El registro no se puede guardar, o `Modify` o `Query.Update` han cambiado su clave primaria |
| `ErrSumOverflow` | El resultado de `Sum` o `GroupBy` no cabe en el tipo de los valores |
| `ErrReadOnly` | Se intenta escribir dentro de un `View`, o con un fichero abierto con `ReadOnly` |
| `ErrTxDone`, `ErrClosed` | Se usa una transacción acabada o una base de datos cerrada |
| `ErrNoShared` | `Options.Shared` no está en este sistema |
| `ErrNoTable` | La tabla no existe: `OpenStore` u `OpenAll` con [`MustExist`](07-file.md#mustexist), o `tx.Table` |
| `ErrTableExists`, `ErrIndexExists`, `ErrNoSerial` | Solo con [tablas sin estructuras](10-dynamic-tables.md) |

## Límites

| Límite | Valor | Error |
|---|---|---|
| Un registro | 16 MB | `ErrValueTooLarge` |
| Una clave primaria, o los campos de un índice más la clave primaria | 1024 bytes | `ErrKeyTooLarge` |
| El nombre de una tabla, campo o índice | 64 bytes | `ErrSchema` |
| El `serial` más grande | 9.223.372.036.854.775.807 | `ErrSerialFull` |

El de las claves es el que se puede encontrar sin querer: si pones un índice a un campo de
texto, limita su longitud antes de guardarlo. Con páginas de menos de 4096 bytes,
el límite es un cuarto de página. Buscar un texto más largo no es ningún error: no se encuentra.

## Problemas con el disco

| Error | Quiere decir | Qué hay que hacer |
|---|---|---|
| `ErrFailed` | El disco ha fallado justo al confirmar | Cerrar y volver a abrir |
| `ErrCorrupt` | El fichero está dañado | Restaurar una copia |
| `ErrVersion` | El fichero está bien, pero tiene [otra versión del formato](11-file-format.md#versiones-del-formato) | Actualizar goisam; si es más antigua, `Upgrade` |
| `ErrTxBroken` | Una operación ha fallado a medias dentro de una transacción | La transacción se descarta sola |

Cuando el disco falla en plena confirmación, no se puede saber si los cambios se han
guardado. Al reabrir el fichero encontrarás todos los de aquella transacción o ninguno, y todos
los anteriores. Con [`SyncEvery`](07-file.md#syncevery) también pueden faltar los últimos de antes:
los que todavía no habían llegado al disco.

Si el disco está lleno, el `Update` da el error del sistema y no cambia nada: el fichero vuelve
al tamaño de antes y puedes continuar. Borrar registros también necesita un poco de espacio,
porque nunca se modifica nada en el mismo sitio hasta que el cambio está confirmado.

Cada página del fichero lleva un código de comprobación. Si el disco devuelve datos
equivocados, tendrás `ErrCorrupt` en lugar de datos falsos. Si no hay ninguna copia,
[`goisam recover`](07-file.md#recuperar-un-fichero-dañado) salva lo que se puede leer de un fichero dañado.

Siguiente: [Recetas](09-recipes.md).
