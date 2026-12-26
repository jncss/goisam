# 12. Referencia

[English](../en/12-reference.md) · [Català](../ca/12-reference.md) · **Español**

Todas las funciones y tipos del paquete, cada uno con un ejemplo. Las otras páginas explican cómo
usarlos juntos; esta es para encontrar uno concreto.

En los ejemplos, `db` es una base de datos abierta, `clients`, `invoices` y `lines` son `Store` de las
estructuras `Client`, `Invoice` y `Line`, `shop` es una estructura con todas las tablas, como en
[`OpenAll`](#openall), y `ctx` es un `context.Context`.

## Índice

**[La base de datos](#la-base-de-datos)**

| Función | Qué hace |
|---|---|
| [`Open`](#open) | Abre el fichero, o lo crea si no existe. |
| [`OpenMemory`](#openmemory) | Crea una base de datos vacía en memoria, sin ningún fichero. |
| [`Options`](#options) | Cómo se abre el fichero: caché, permisos, `Shared` para varios procesos, `ReadOnly`... |
| [`DB.Update`](#dbupdate) | Ejecuta `f` en una transacción de escritura. |
| [`DB.View`](#dbview) | Ejecuta `f` en una transacción de lectura: todo lo que lee es del mismo momento. |
| [`DB.UpdateContext`](#dbupdatecontext) | Un `Update` que se detiene cuando se acaba `ctx`: mientras espera el turno, mientras lee y antes del commit. |
| [`DB.ViewContext`](#dbviewcontext) | Un `View` cuyas consultas se detienen cuando se acaba `ctx`. |
| [`Tx.Context`](#txcontext) | El contexto de `UpdateContext` o `ViewContext`, o `context.Background()`. |
| [`DB.Close`](#dbclose) | Cierra el fichero. |
| [`DB.Check`](#dbcheck) | Lee todo el fichero y lo comprueba: sumas de control, estructura e índices. |
| [`DB.CheckContext`](#dbcheckcontext) | Un `DB.Check` que se detiene cuando se acaba `ctx`. |
| [`DB.Sync`](#dbsync) | Con `SyncEvery`, espera a que todo esté en el disco. |
| [`DB.Stats`](#dbstats) | Contadores internos: páginas, espacio libre, caché, versión del formato... |
| [`DB.CopyTo`](#dbcopyto) | Copia la base de datos a un fichero nuevo y compacto, mientras se usa. |
| [`DB.CopyToContext`](#dbcopytocontext) | Un `DB.CopyTo` que se detiene cuando se acaba `ctx`. |
| [`DB.Backup`](#dbbackup) | Hace una copia de seguridad comprimida y comprobada en una carpeta. |
| [`DB.BackupContext`](#dbbackupcontext) | Un `DB.Backup` que se detiene cuando se acaba `ctx`. |
| [`BackupOptions`](#backupoptions) | Opciones de `Backup`: `Keep` es cuántas copias de la base de datos hay que conservar, contando la nueva; las más viejas se borran (0 = ninguna). |
| [`Restore`](#restore) | Crea una base de datos a partir de una copia de seguridad. |
| [`RestoreContext`](#restorecontext) | Un `Restore` que se detiene cuando se acaba `ctx`. |
| [`RestoreMemory`](#restorememory) | Abre una copia de seguridad en memoria, sin escribir ningún fichero. |
| [`Upgrade`](#upgrade) | Convierte un fichero de la versión anterior del formato en uno nuevo. |
| [`UpgradeContext`](#upgradecontext) | Un `Upgrade` que se detiene cuando se acaba `ctx`. |
| [`DB.Dump`](#dbdump) | Escribe las tablas en JSON, un objeto por línea, mientras se usa la base de datos. |
| [`Load`](#load) | Carga lo que escribe `Dump`, en una base de datos nueva o en una que ya existe. |
| [`DB.Load`](#dbload) | Carga lo que escribe `Dump` en esta base de datos, mientras se usa. |
| [`LoadStats`](#loadstats) | Qué ha cargado `Load`: tablas y registros. |

**[Tablas con estructuras](#tablas-con-estructuras)**

| Función | Qué hace |
|---|---|
| [`OpenStore`](#openstore) | Abre una tabla para guardar estructuras `T`, y la crea o la adapta a `T`. |
| [`OpenAll`](#openall) | Abre todas las tablas de una estructura que incluye `Tables`, en una sola transacción. |
| [`Tables.Update`](#tablesupdate) | Como `DB.Update`, pero `f` recibe las tablas ya dentro de la transacción. |
| [`Tables.View`](#tablesview) | Como `DB.View`, con las tablas ya dentro de la transacción. |
| [`Tables.UpdateContext`](#tablesupdatecontext) | `Tables.Update` con un contexto, como `DB.UpdateContext`. |
| [`Tables.ViewContext`](#tablesviewcontext) | `Tables.View` con un contexto, como `DB.ViewContext`. |
| [`Tables.With`](#tableswith) | Las tablas ligadas a una transacción que ya está abierta. |
| [`Store.With`](#storewith) | La misma tabla ligada a una transacción. |
| [`Validator`](#validator) | Si la estructura tiene este método, se llama antes de guardar cada registro. |

**[Registros](#registros)**

| Función | Qué hace |
|---|---|
| [`Store.Insert`](#storeinsert) | Añade registros, todos o ninguno. |
| [`Store.Get`](#storeget) | El registro con esta clave primaria, o `ErrNotFound`. |
| [`Store.Exists`](#storeexists) | Si hay un registro con esta clave primaria, sin leerlo. |
| [`Store.Update`](#storeupdate) | Sustituye los registros que tienen la misma clave primaria, o da `ErrNotFound`. |
| [`Store.Modify`](#storemodify) | Lee un registro, lo cambia con `f` y lo guarda, sin que nadie pueda cambiarlo en medio. |
| [`Store.Upsert`](#storeupsert) | Sustituye los registros que ya están e inserta los demás. |
| [`Store.Delete`](#storedelete) | Borra el registro con esta clave primaria. |
| [`Store.Clear`](#storeclear) | Borra todos los registros a la vez, sin leerlos, y por eso no necesita memoria. |

**[Consultas](#consultas)**

| Función | Qué hace |
|---|---|
| [`Store.All`](#storeall) | Recorre todos los registros en el orden de la clave primaria. |
| [`Store.By`](#storeby) | Empieza una consulta en el orden de un índice. |
| [`Store.Where`](#storewhere) | Empieza una consulta con los registros que cumplen `f`. |
| [`Store.OrderBy`](#storeorderby) | Empieza una consulta con todos los registros, ordenados en memoria. |
| [`Query.Eq`](#queryeq) | Los registros con estos valores en los primeros campos del índice. |
| [`Query.Prefix`](#queryprefix) | Los registros con una cadena que empieza como el último valor. |
| [`Query.From`](#queryfrom) | A partir de estos valores, incluidos. |
| [`Query.To`](#queryto) | Hasta estos valores, incluidos. |
| [`Query.After`](#queryafter) | Después de estos valores, sin incluirlos. |
| [`Query.Before`](#querybefore) | Antes de estos valores, sin incluirlos. |
| [`Query.AfterRecord`](#queryafterrecord) | Los registros que van después de `rec` en el orden de la consulta. |
| [`Query.Where`](#querywhere) | De los registros de la consulta, los que cumplen `f`. |
| [`Query.OrderBy`](#queryorderby) | Ordena los registros en memoria. |
| [`Asc`](#asc) | Una comparación para `OrderBy`, de menor a mayor. |
| [`Desc`](#desc) | Una comparación para `OrderBy`, de mayor a menor. |
| [`Fold`](#fold) | En minúsculas y sin acentos, como hacen los índices `text`. |
| [`Query.Reverse`](#queryreverse) | Invierte el orden de los resultados. |
| [`Query.Limit`](#querylimit) | Como mucho `n` registros, los primeros después de filtrar y ordenar. |
| [`Query.WithContext`](#querywithcontext) | Hace que la consulta se detenga, con `ctx.Err()`, cuando se acaba `ctx`. |
| [`Query.All`](#queryall) | Recorre los registros de la consulta. |
| [`Query.Slice`](#queryslice) | Todos los registros de la consulta, en un slice. |
| [`Query.First`](#queryfirst) | El primer registro de la consulta, o `ErrNotFound`. |
| [`Query.Count`](#querycount) | Cuántos registros tiene la consulta. |
| [`Query.Keys`](#querykeys) | Los valores del índice seguidos de los de la clave primaria, sin leer los registros, que es más rápido. |
| [`Query.Explain`](#queryexplain) | Ejecuta la consulta y dice cuántos registros ha leído y devuelto. |
| [`Plan.String`](#planstring) | El resultado de `Explain` en una línea. |
| [`Query.Update`](#queryupdate) | Cambia todos los registros de la consulta con `f`, en una transacción. |
| [`Query.Delete`](#querydelete) | Borra todos los registros de la consulta, o ninguno. |

**[Totales](#totales)**

| Función | Qué hace |
|---|---|
| [`Sum`](#sum) | Suma un valor de cada registro. |
| [`Summarize`](#summarize) | Como `Sum`, y además cuántos hay, el menor, el mayor y la media (`Mean`). |
| [`Summary.Mean`](#summarymean) | La media de un `Summary`, o 0 si no hay ningún registro. |
| [`GroupBy`](#groupby) | Un `Summary` para cada valor de `key`. |
| [`CountBy`](#countby) | Cuántos registros hay para cada valor de `key`. |

**[Relaciones](#relaciones)**

| Función | Qué hace |
|---|---|
| [`Join`](#join) | Cada registro de la consulta con aquel al que se refiere su campo `ref`. |
| [`JoinMany`](#joinmany) | Cada registro de la consulta con todos los de `from` que se refieren a él. |

**[Tablas sin estructuras](#tablas-sin-estructuras)**

| Función | Qué hace |
|---|---|
| [`Tx.CreateTable`](#txcreatetable) | Crea una tabla vacía a partir de un `Def`, con sus `Field`, `Key` e `Index`. |
| [`Tx.Table`](#txtable) | Abre una tabla, o da `ErrNoTable`. |
| [`Tx.Tables`](#txtables) | Los nombres de todas las tablas, ordenados. |
| [`Tx.DropTable`](#txdroptable) | Elimina una tabla con todos sus datos. |
| [`Tx.RenameTable`](#txrenametable) | Cambia el nombre de una tabla sin tocar sus datos. |
| [`MaxName`](#maxname) | La longitud máxima, en bytes, del nombre de una tabla, un campo o un índice. |
| [`Table.Insert`](#tableinsert) | Añade un registro. |
| [`Table.InsertSerial`](#tableinsertserial) | Como `Insert`, y devuelve el número que ha tomado el campo `Serial`. |
| [`Table.Get`](#tableget) | El registro con esta clave primaria, o `ErrNotFound`. |
| [`Table.Update`](#tableupdate) | Sustituye el registro con la misma clave primaria, o da `ErrNotFound`. |
| [`Table.Upsert`](#tableupsert) | Inserta el registro o sustituye el que tiene la misma clave primaria. |
| [`Table.Delete`](#tabledelete) | Borra el registro con esta clave primaria, o da `ErrNotFound`. |
| [`Table.DeleteAll`](#tabledeleteall) | Borra varios registros a la vez, o ninguno. |
| [`Table.Clear`](#tableclear) | Borra todos los registros a la vez, sin leerlos. |
| [`Table.Columns`](#tablecolumns) | Los nombres de los campos, en el orden de los registros. |
| [`Table.Def`](#tabledef) | Toda la definición: campos, clave e índices. |
| [`Table.AddField`](#tableaddfield) | Añade un campo al final, sin reescribir ningún registro. |
| [`Table.DropField`](#tabledropfield) | Quita un campo que no está en ninguna clave. |
| [`Table.RenameField`](#tablerenamefield) | Cambia el nombre de un campo sin tocar los datos. |
| [`Table.AddIndex`](#tableaddindex) | Crea un índice y lo rellena. |
| [`Table.DropIndex`](#tabledropindex) | Elimina un índice. |
| [`Table.RenameIndex`](#tablerenameindex) | Cambia el nombre de un índice, sin rehacerlo. |
| [`Table.AddRef`](#tableaddref) | Hace que un campo tenga que tener la clave primaria de un registro de `target`. |
| [`Table.DropRef`](#tabledropref) | Quita la referencia de un campo. |
| [`Table.SetTime`](#tablesettime) | Dice si un campo `Int64` es una fecha. |
| [`Table.LastSerial`](#tablelastserial) | El último número del campo `Serial`, o 0. |
| [`Table.AdvanceSerial`](#tableadvanceserial) | Hace que la numeración continúe después de `n`. |
| [`Table.Cursor`](#tablecursor) | Un cursor sobre un índice (`""` = clave primaria), sin posición. |

**[Cursores](#cursores)**

| Función | Qué hace |
|---|---|
| [`Cursor.First`](#cursorfirst) | Va al primer registro. |
| [`Cursor.Last`](#cursorlast) | Va al último registro. |
| [`Cursor.Next`](#cursornext) | Pasa al registro siguiente. |
| [`Cursor.Prev`](#cursorprev) | Pasa al registro anterior. |
| [`Cursor.Seek`](#cursorseek) | Va al primer registro que coincide con `vals` o que va después. |
| [`Cursor.SeekGT`](#cursorseekgt) | Va al primer registro después de todos los que coinciden con `vals`. |
| [`Cursor.SeekLE`](#cursorseekle) | Va al último registro que coincide con `vals` o que va antes. |
| [`Cursor.SeekLT`](#cursorseeklt) | Va al último registro antes de todos los que coinciden con `vals`. |
| [`Cursor.Valid`](#cursorvalid) | Si el cursor está sobre un registro. |
| [`Cursor.Row`](#cursorrow) | Lee el registro actual. |
| [`Cursor.Key`](#cursorkey) | Los valores de la clave actual sin leer el registro, que es más rápido. |
| [`Cursor.Matches`](#cursormatches) | Si los primeros campos de la clave actual son exactamente `vals`. |
| [`Cursor.Compare`](#cursorcompare) | Compara la clave actual con `vals`: negativo si va antes, 0 si coincide y positivo si va después. |
| [`Cursor.Err`](#cursorerr) | El error de la última operación. |
| [`Prefix`](#prefix) | El principio de una cadena, para buscar con un cursor. |

**[Errores](#errores)**

| Función | Qué hace |
|---|---|
| [`ConflictError`](#conflicterror) | Con `ErrDuplicate`, `ErrNoRef` y `ErrInUse`, qué tabla y qué campos lo han causado. |

## La base de datos

Se explica en [El fichero](07-file.md) y en [Transacciones](05-transactions.md).

### `Open`

`func Open(path string, opts *Options) (*DB, error)`

Abre el fichero, o lo crea si no existe. Con `nil`, las opciones por defecto.

```go
db, err := goisam.Open("data.db", nil)
if err != nil {
	return err
}
defer db.Close()
```

### `OpenMemory`

`func OpenMemory(opts *Options) (*DB, error)`

Crea una base de datos vacía en memoria, sin ningún fichero. `Close` pierde todos los datos. Ver
[En memoria](07-file.md#en-memoria).

```go
db, err := goisam.OpenMemory(nil)
if err != nil {
	return err
}
defer db.Close() // aquí se pierden los datos
```

### `Options`

`type Options struct`

Cómo se abre el fichero: caché, permisos, `Shared` para varios procesos, `ReadOnly`... Los campos están en [Opciones](07-file.md#opciones).

```go
db, err := goisam.Open("data.db", &goisam.Options{
	MustExist:   true,        // no crees ni el fichero ni las tablas
	Shared:      true,        // otros procesos también pueden abrirlo
	BusyTimeout: time.Minute, // cuánto espera Update su turno
})
```

### `DB.Update`

`func (db *DB) Update(f func(tx *Tx) error) error`

Ejecuta `f` en una transacción de escritura. Si `f` devuelve un error, no se guarda nada. Los `Store` se usan dentro con `With`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	clients, invoices := clients.With(tx), invoices.With(tx)
	c := Client{Name: "Anna"}
	if err := clients.Insert(&c); err != nil {
		return err // no se guarda ninguno
	}
	return invoices.Insert(&Invoice{ClientID: c.ID, Total: 1200})
})
```

### `DB.View`

`func (db *DB) View(f func(tx *Tx) error) error`

Ejecuta `f` en una transacción de lectura: todo lo que lee es del mismo momento.

```go
err := db.View(func(tx *goisam.Tx) error {
	n, err := clients.With(tx).By("").Count()
	if err != nil {
		return err
	}
	total, err := goisam.Sum(invoices.With(tx).By(""), func(i *Invoice) int64 { return i.Total })
	fmt.Println(n, total)
	return err
})
```

### `DB.UpdateContext`

`func (db *DB) UpdateContext(ctx context.Context, f func(tx *Tx) error) error`

Un `Update` que se detiene cuando se acaba `ctx`: mientras espera el turno, mientras lee y antes del commit. Entonces no guarda nada y devuelve `ctx.Err()`.

```go
err := db.UpdateContext(ctx, func(tx *goisam.Tx) error {
	return clients.With(tx).Insert(&Client{Name: "Anna"})
})
if errors.Is(err, context.Canceled) {
	return nil // no se ha guardado nada
}
```

### `DB.ViewContext`

`func (db *DB) ViewContext(ctx context.Context, f func(tx *Tx) error) error`

Un `View` cuyas consultas se detienen cuando se acaba `ctx`.

```go
err := db.ViewContext(ctx, func(tx *goisam.Tx) error {
	list, err := invoices.With(tx).By("client").Eq(7).Slice()
	fmt.Println(len(list))
	return err
})
```

### `Tx.Context`

`func (tx *Tx) Context() context.Context`

El contexto de `UpdateContext` o `ViewContext`, o `context.Background()`.

```go
err := db.UpdateContext(ctx, func(tx *goisam.Tx) error {
	req, err := http.NewRequestWithContext(tx.Context(), "GET", "http://localhost/", nil)
	fmt.Println(req, err)
	return err
})
```

### `DB.Close`

`func (db *DB) Close() error`

Cierra el fichero. Espera a que acabe el `Update` en curso y, con [`SyncEvery`](07-file.md#syncevery), a que todo esté en el disco.

```go
if err := db.Close(); err != nil {
	return err
}
```

### `DB.Check`

`func (db *DB) Check() error`

Lee todo el fichero y lo comprueba: sumas de control, estructura e índices. No detiene las escrituras.

```go
if err := db.Check(); errors.Is(err, goisam.ErrCorrupt) {
	log.Println("the file is damaged:", err)
}
```

### `DB.CheckContext`

`func (db *DB) CheckContext(ctx context.Context) error`

Como [`DB.Check`](#dbcheck), pero se detiene con `ctx.Err()` cuando se acaba `ctx`.

```go
err := db.CheckContext(ctx)
```

### `DB.Sync`

`func (db *DB) Sync() error`

Espera a que todo lo confirmado antes esté en el disco. Solo hace falta con [`SyncEvery`](07-file.md#syncevery): sin él, cada `Update` ya espera. Dentro de un `Update`, no incluye lo que ha hecho este.

```go
if err := clients.Insert(&Client{Name: "Anna"}); err != nil {
	return err
}
if err := db.Sync(); err != nil { // ahora está en el disco
	return err
}
```

### `DB.Stats`

`func (db *DB) Stats() Stats`

Contadores internos: páginas, espacio libre, caché, versión del formato... Y [lo que se ha hecho](07-file.md#logger) desde que se abrió el fichero: lecturas, escrituras, esperas.

```go
s := db.Stats()
fmt.Println(s.NumPages*uint64(s.PageSize), "bytes,", s.FreePages, "free pages")
```

### `DB.CopyTo`

`func (db *DB) CopyTo(path string) error`

Copia la base de datos a un fichero nuevo y compacto, mientras se usa. No sobrescribe nunca ningún fichero.

```go
err := db.CopyTo("compact.db")
```

### `DB.CopyToContext`

`func (db *DB) CopyToContext(ctx context.Context, path string) error`

Como [`DB.CopyTo`](#dbcopyto), pero se detiene con `ctx.Err()` cuando se acaba `ctx`, y no deja ningún fichero.

```go
err := db.CopyToContext(ctx, "compact.db")
```

### `DB.Backup`

`func (db *DB) Backup(dir string, opts *BackupOptions) (string, error)`

Hace una copia de seguridad comprimida y comprobada en una carpeta. `opts` puede ser `nil`.

```go
name, err := db.Backup("backups", nil)
if err != nil {
	return err
}
fmt.Println(name) // backups/data-20261231-235959Z.db.gz
```

### `DB.BackupContext`

`func (db *DB) BackupContext(ctx context.Context, dir string, opts *BackupOptions) (string, error)`

Como [`DB.Backup`](#dbbackup), pero se detiene con `ctx.Err()` cuando se acaba `ctx`, no deja ningún fichero y no borra ninguna copia antigua.

```go
name, err := db.BackupContext(ctx, "backups", nil)
if err != nil {
	return err
}
fmt.Println(name)
```

### `BackupOptions`

`type BackupOptions struct`

Opciones de `Backup`: `Keep` es cuántas copias de la base de datos hay que conservar, contando la nueva; las más viejas se borran (0 = ninguna).

```go
name, err := db.Backup("backups", &goisam.BackupOptions{Keep: 30})
```

### `Restore`

`func Restore(backup, path string) error`

Crea una base de datos a partir de una copia de seguridad. La comprueba toda y no sobrescribe nunca nada. Una copia de la versión anterior del formato la convierte, como hace `Upgrade`.

```go
err := goisam.Restore("backups/data-20261231-235959Z.db.gz", "data.db")
```

### `RestoreContext`

`func RestoreContext(ctx context.Context, backup, path string) error`

Como [`Restore`](#restore), pero se detiene con `ctx.Err()` cuando se acaba `ctx`, y no deja ningún fichero.

```go
err := goisam.RestoreContext(ctx, "backups/data-20261231-235959Z.db.gz", "data.db")
```

### `RestoreMemory`

`func RestoreMemory(backup string, opts *Options) (*DB, error)`

Abre una copia de seguridad en memoria, sin escribir ningún fichero. Acepta y comprueba lo mismo que `Restore`. Lo que se cambia se pierde con `Close`, y la copia queda como estaba. Ver [En memoria](07-file.md#en-memoria).

```go
db, err := goisam.RestoreMemory("backups/data-20261231-235959Z.db.gz", nil)
if err != nil {
	return err
}
defer db.Close() // la copia no se modifica
```

### `Upgrade`

`func Upgrade(from, to string) error`

Convierte un fichero de la versión anterior del formato, que `Open` rechaza con `ErrVersion`, en un fichero nuevo con la actual. No toca el viejo, y comprueba el nuevo antes de darle el nombre.

```go
if _, err := goisam.Open("data.db", nil); errors.Is(err, goisam.ErrVersion) {
	err = goisam.Upgrade("data.db", "data-new.db")
}
```

### `UpgradeContext`

`func UpgradeContext(ctx context.Context, from, to string) error`

Como [`Upgrade`](#upgrade), pero se detiene con `ctx.Err()` cuando se acaba `ctx`, y no deja ningún fichero.

```go
err := goisam.UpgradeContext(ctx, "data.db", "data-new.db")
```

### `DB.Dump`

`func (db *DB) Dump(w io.Writer, tables ...string) error`

Escribe las tablas en JSON, un objeto por línea, mientras se usa la base de datos. Sin nombres, todas. La última línea dice cuántas tablas y registros hay, para que `Load` se dé cuenta si se ha cortado. A diferencia de una copia de seguridad, no depende del formato del fichero.

```go
f, err := os.Create("data.json")
if err != nil {
	return err
}
defer f.Close()
err = db.Dump(f)
```

### `Load`

`func Load(path string, r io.Reader) (LoadStats, error)`

Carga lo que escribe `Dump`. Si `path` no existe lo crea; si existe, le añade las tablas y los registros. Todo o nada. Un dump cortado no se carga.

```go
f, err := os.Open("data.json")
if err != nil {
	return err
}
defer f.Close()
st, err := goisam.Load("new.db", f)
```

### `DB.Load`

`func (db *DB) Load(r io.Reader) (LoadStats, error)`

Carga lo que escribe `Dump` en esta base de datos, mientras se usa. Añade las tablas y los registros, todo o nada. Nadie más puede escribir hasta que acaba. Si tu estructura no es exactamente la del dump, carga primero y llama a `OpenStore` después.

```go
f, err := os.Open("data.json")
if err != nil {
	return err
}
defer f.Close()
st, err := db.Load(f)
```

### `LoadStats`

`type LoadStats struct`

Qué ha cargado `Load`: tablas y registros.

```go
st, err := goisam.Load("new.db", os.Stdin)
if err != nil {
	return err
}
fmt.Println(st.Tables, "tables,", st.Records, "records")
```

## Tablas con estructuras

Se explica en [Estructuras y tags](02-structs.md) y en [Transacciones](05-transactions.md).

### `OpenStore`

`func OpenStore[T any](db *DB, name string) (*Store[T], error)`

Abre una tabla para guardar estructuras `T`, y la crea o la adapta a `T`. Con [`MustExist`](07-file.md#mustexist) no la crea: `ErrNoTable`. Los tags están en [Estructuras y tags](02-structs.md).

```go
clients, err := goisam.OpenStore[Client](db, "clients")
if err != nil {
	return err
}
```

### `OpenAll`

`func OpenAll[T any](db *DB) (*T, error)`

Abre todas las tablas de una estructura que incluye `Tables`, en una sola transacción. Con [`MustExist`](07-file.md#mustexist), si falta alguna, `ErrNoTable`. También rellena los [campos `Query`](05-transactions.md#un-campo-para-cada-índice), uno para cada índice.

```go
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients"`
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`
}

shop, err := goisam.OpenAll[Shop](db)
if err != nil {
	return err
}
err = shop.Clients.Insert(&Client{Name: "Anna"})
```

### `Tables.Update`

`func (g *Tables[T]) Update(f func(*T) error) error`

Como `DB.Update`, pero `f` recibe las tablas ya dentro de la transacción. Dentro de otra transacción, continúa en aquella.

```go
err := shop.Update(func(s *Shop) error {
	c := Client{Name: "Anna"}
	if err := s.Clients.Insert(&c); err != nil {
		return err
	}
	return s.Invoices.Insert(&Invoice{ClientID: c.ID})
})
```

### `Tables.View`

`func (g *Tables[T]) View(f func(*T) error) error`

Como `DB.View`, con las tablas ya dentro de la transacción.

```go
err := shop.View(func(s *Shop) error {
	n, err := s.Invoices.By("client").Eq(7).Count()
	fmt.Println(n)
	return err
})
```

### `Tables.UpdateContext`

`func (g *Tables[T]) UpdateContext(ctx context.Context, f func(*T) error) error`

`Tables.Update` con un contexto, como `DB.UpdateContext`.

```go
err := shop.UpdateContext(ctx, func(s *Shop) error {
	return s.Clients.Insert(&Client{Name: "Anna"})
})
```

### `Tables.ViewContext`

`func (g *Tables[T]) ViewContext(ctx context.Context, f func(*T) error) error`

`Tables.View` con un contexto, como `DB.ViewContext`.

```go
err := shop.ViewContext(ctx, func(s *Shop) error {
	n, err := s.Clients.By("").Count()
	fmt.Println(n)
	return err
})
```

### `Tables.With`

`func (g *Tables[T]) With(tx *Tx) *T`

Las tablas ligadas a una transacción que ya está abierta.

```go
err := db.Update(func(tx *goisam.Tx) error {
	s := shop.With(tx)
	return s.Clients.Delete(7)
})
```

### `Store.With`

`func (s *Store[T]) With(tx *Tx) *Store[T]`

La misma tabla ligada a una transacción. Dentro de un `Update`, sin esto da `ErrNeedWith`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	return clients.With(tx).Modify(func(c *Client) { c.Zone = 2 }, 7)
})
```

### `Validator`

`type Validator interface{ Validate() error }`

Si la estructura tiene este método, se llama antes de guardar cada registro. Su error también es `ErrInvalid`.

```go
type Product struct {
	Code  string `goisam:"code,key"`
	Price int64  `goisam:"price"`
}

func (p *Product) Validate() error {
	p.Code = strings.TrimSpace(p.Code) // también puede arreglar el registro
	if p.Price < 0 {
		return errors.New("the price cannot be negative")
	}
	return nil
}
```

## Registros

Se explica en [Guardar y leer registros](03-records.md).

### `Store.Insert`

`func (s *Store[T]) Insert(recs ...*T) error`

Añade registros, todos o ninguno. Rellena los campos `serial`.

```go
anna, biel := Client{Name: "Anna"}, Client{Name: "Biel"}
if err := clients.Insert(&anna, &biel); errors.Is(err, goisam.ErrDuplicate) {
	return err
}
fmt.Println(anna.ID, biel.ID) // los números que les han tocado
```

### `Store.Get`

`func (s *Store[T]) Get(key ...any) (T, error)`

El registro con esta clave primaria, o `ErrNotFound`.

```go
c, err := clients.Get(7)
if errors.Is(err, goisam.ErrNotFound) {
	fmt.Println("there is no client 7")
}
l, err := lines.Get(invoiceID, 1) // una clave de dos campos
```

### `Store.Exists`

`func (s *Store[T]) Exists(key ...any) (bool, error)`

Si hay un registro con esta clave primaria, sin leerlo.

```go
ok, err := clients.Exists(7)
```

### `Store.Update`

`func (s *Store[T]) Update(recs ...*T) error`

Sustituye los registros que tienen la misma clave primaria, o da `ErrNotFound`.

```go
c, err := clients.Get(7)
if err != nil {
	return err
}
c.City = "Vic"
err = clients.Update(&c)
```

### `Store.Modify`

`func (s *Store[T]) Modify(f func(*T), key ...any) error`

Lee un registro, lo cambia con `f` y lo guarda, sin que nadie pueda cambiarlo en medio.

```go
err := clients.Modify(func(c *Client) { c.Age++ }, 7)
```

### `Store.Upsert`

`func (s *Store[T]) Upsert(recs ...*T) error`

Sustituye los registros que ya están e inserta los demás.

```go
err := clients.Upsert(&Client{ID: 7, Name: "Anna"})
```

### `Store.Delete`

`func (s *Store[T]) Delete(key ...any) error`

Borra el registro con esta clave primaria. Con referencias puede dar `ErrInUse`, o borrar otros en cascada.

```go
err := clients.Delete(7)
if errors.Is(err, goisam.ErrInUse) {
	fmt.Println("client 7 has invoices")
}
```

### `Store.Clear`

`func (s *Store[T]) Clear() error`

Borra todos los registros a la vez, sin leerlos, y por eso no necesita memoria. Los índices y la numeración se conservan. Si registros de otra tabla se refieren a ellos, `ErrInUse`.

```go
err := lines.Clear()
```

## Consultas

Se explica en [Consultas](04-queries.md). Una `Query` no lee nada hasta que se llama `All`, `Slice`, `First` o `Count`, y sus métodos devuelven una copia.

### `Store.All`

`func (s *Store[T]) All() iter.Seq2[T, error]`

Recorre todos los registros en el orden de la clave primaria.

```go
for c, err := range clients.All() {
	if err != nil {
		return err
	}
	fmt.Println(c.Name)
}
```

### `Store.By`

`func (s *Store[T]) By(index string) Query[T]`

Empieza una consulta en el orden de un índice. `""` es la clave primaria.

```go
q := clients.By("city").Eq("Girona")
```

### `Store.Where`

`func (s *Store[T]) Where(f func(*T) bool) Query[T]`

Empieza una consulta con los registros que cumplen `f`. Los lee todos: mira `Query.Where`.

```go
young, err := clients.Where(func(c *Client) bool { return c.Age < 30 }).Slice()
```

### `Store.OrderBy`

`func (s *Store[T]) OrderBy(cmps ...func(a, b *T) int) Query[T]`

Empieza una consulta con todos los registros, ordenados en memoria.

```go
oldest, err := clients.OrderBy(goisam.Desc(func(c *Client) int { return c.Age })).Limit(10).Slice()
```

### `Query.Eq`

`func (q Query[T]) Eq(vals ...any) Query[T]`

Los registros con estos valores en los primeros campos del índice.

```go
q := clients.By("city_name").Eq("Girona", "Anna")
noTaxID := clients.By("taxid").Eq(nil) // los que son nil
```

### `Query.Prefix`

`func (q Query[T]) Prefix(vals ...any) Query[T]`

Los registros con una cadena que empieza como el último valor. Los demás tienen que ser iguales, como en `Eq`.

```go
q := clients.By("city_name").Prefix("Girona", "An")
```

### `Query.From`

`func (q Query[T]) From(vals ...any) Query[T]`

A partir de estos valores, incluidos.

```go
q := invoices.By("").From(100) // el 100 y los siguientes
```

### `Query.To`

`func (q Query[T]) To(vals ...any) Query[T]`

Hasta estos valores, incluidos.

```go
q := invoices.By("").To(100) // hasta el 100
```

### `Query.After`

`func (q Query[T]) After(vals ...any) Query[T]`

Después de estos valores, sin incluirlos.

```go
q := invoices.By("").After(100) // del 101 en adelante
```

### `Query.Before`

`func (q Query[T]) Before(vals ...any) Query[T]`

Antes de estos valores, sin incluirlos.

```go
q := invoices.By("").Before(100) // hasta el 99
```

### `Query.AfterRecord`

`func (q Query[T]) AfterRecord(rec *T) Query[T]`

Los registros que van después de `rec` en el orden de la consulta. Sirve para la [paginación](09-recipes.md); `nil` es la primera página.

```go
var last *Invoice // el último de la página anterior
page, err := invoices.By("").Reverse().AfterRecord(last).Limit(20).Slice()
```

### `Query.Where`

`func (q Query[T]) Where(f func(*T) bool) Query[T]`

De los registros de la consulta, los que cumplen `f`. Los lee todos: primero acótalos con un índice.

```go
q := clients.By("city").Eq("Vic").Where(func(c *Client) bool { return !c.Inactive })
```

### `Query.OrderBy`

`func (q Query[T]) OrderBy(cmps ...func(a, b *T) int) Query[T]`

Ordena los registros en memoria. Cada función deshace los empates de la anterior.

```go
q := clients.By("city").Eq("Vic").OrderBy(
	goisam.Desc(func(c *Client) int { return c.Age }),
	goisam.Asc(func(c *Client) string { return c.Name }))
```

### `Asc`

`func Asc[T any, K cmp.Ordered](key func(*T) K) func(a, b *T) int`

Una comparación para `OrderBy`, de menor a mayor.

```go
byName := goisam.Asc(func(c *Client) string { return c.Name })
q := clients.OrderBy(byName)
```

### `Desc`

`func Desc[T any, K cmp.Ordered](key func(*T) K) func(a, b *T) int`

Una comparación para `OrderBy`, de mayor a menor.

```go
q := invoices.OrderBy(goisam.Desc(func(i *Invoice) int64 { return i.Total }))
```

### `Fold`

`func Fold(s string) string`

En minúsculas y sin acentos, como hacen los índices `text`. Útil en `Where` y `OrderBy`.

```go
q := clients.OrderBy(goisam.Asc(func(c *Client) string { return goisam.Fold(c.Name) }))
fmt.Println(goisam.Fold("Àngels")) // angels
```

### `Query.Reverse`

`func (q Query[T]) Reverse() Query[T]`

Invierte el orden de los resultados.

```go
latest, err := invoices.By("").Reverse().Limit(10).Slice()
```

### `Query.Limit`

`func (q Query[T]) Limit(n int) Query[T]`

Como mucho `n` registros, los primeros después de filtrar y ordenar.

```go
first10, err := clients.By("city").Eq("Vic").Limit(10).Slice()
```

### `Query.WithContext`

`func (q Query[T]) WithContext(ctx context.Context) Query[T]`

Hace que la consulta se detenga, con `ctx.Err()`, cuando se acaba `ctx`.

```go
list, err := clients.By("city").Eq("Vic").WithContext(ctx).Slice()
```

### `Query.All`

`func (q Query[T]) All() iter.Seq2[T, error]`

Recorre los registros de la consulta. Si hay un error, llega en la última iteración.

```go
for c, err := range clients.By("city").Eq("Girona").All() {
	if err != nil {
		return err
	}
	fmt.Println(c.Name)
}
```

### `Query.Slice`

`func (q Query[T]) Slice() ([]T, error)`

Todos los registros de la consulta, en un slice.

```go
list, err := clients.By("city").Eq("Girona").Slice()
```

### `Query.First`

`func (q Query[T]) First() (T, error)`

El primer registro de la consulta, o `ErrNotFound`.

```go
newest, err := clients.By("since").First()
```

### `Query.Count`

`func (q Query[T]) Count() (int, error)`

Cuántos registros tiene la consulta. Sin `Where`, no los lee.

```go
n, err := clients.By("city").Eq("Vic").Count()
```

### `Query.Keys`

`func (q Query[T]) Keys() iter.Seq2[[]any, error]`

Los valores del índice seguidos de los de la clave primaria, sin leer los registros, que es más rápido. No con `Where` ni `OrderBy`.

```go
for k, err := range clients.By("city").Eq("Vic").Keys() {
	if err != nil {
		return err
	}
	fmt.Println(k[0], k[1]) // la ciudad y el ID
}
```

### `Query.Explain`

`func (q Query[T]) Explain() (Plan, error)`

Ejecuta la consulta y dice cuántos registros ha leído y devuelto. Si lee muchos más, falta un índice.

```go
plan, err := clients.Where(func(c *Client) bool { return c.City == "Vic" }).Explain()
fmt.Println(plan) // clients by primary key: 20000 read, 36 returned, 7.011ms
```

### `Plan.String`

`func (p Plan) String() string`

El resultado de `Explain` en una línea. Los campos `Read`, `Returned`, `Sorted` y `Time` lo dan por partes.

```go
plan, err := clients.By("city").Eq("Vic").Explain()
if err != nil {
	return err
}
fmt.Println(plan.String()) // clients by city: 36 read, 36 returned, 85µs
if plan.Read > 10*plan.Returned {
	log.Println("an index is missing:", plan)
}
```

### `Query.Update`

`func (q Query[T]) Update(f func(*T)) (int, error)`

Cambia todos los registros de la consulta con `f`, en una transacción. Devuelve cuántos.

```go
n, err := clients.By("city").Eq("Girona").Update(func(c *Client) { c.Zone = 17 })
```

### `Query.Delete`

`func (q Query[T]) Delete() (int, error)`

Borra todos los registros de la consulta, o ninguno. Devuelve cuántos.

```go
n, err := clients.Where(func(c *Client) bool { return c.Inactive }).Delete()
```

## Totales

Se explica en [Sumar y agrupar](04-queries.md#sumar-y-agrupar).

### `Sum`

`func Sum[T any, V Number](q Query[T], value func(*T) V) (V, error)`

Suma un valor de cada registro. Si no cabe en el tipo, `ErrSumOverflow`.

```go
total, err := goisam.Sum(invoices.By("client").Eq(7), func(i *Invoice) int64 { return i.Total })
```

### `Summarize`

`func Summarize[T any, V Number](q Query[T], value func(*T) V) (Summary[V], error)`

Como `Sum`, y además cuántos hay, el menor, el mayor y la media (`Mean`).

```go
s, err := goisam.Summarize(invoices.By(""), func(i *Invoice) int64 { return i.Total })
fmt.Println(s.Count, s.Sum, s.Min, s.Max, s.Mean())
```

### `Summary.Mean`

`func (s Summary[V]) Mean() float64`

La media de un `Summary`, o 0 si no hay ningún registro.

```go
s, err := goisam.Summarize(invoices.By("client").Eq(7), func(i *Invoice) int64 { return i.Total })
fmt.Printf("%.2f\n", s.Mean())
```

### `GroupBy`

`func GroupBy[T any, K comparable, V Number](q Query[T], key func(*T) K, value func(*T) V) ([]Group[K, V], error)`

Un `Summary` para cada valor de `key`. Solo se guardan en memoria los resúmenes.

```go
perClient, err := goisam.GroupBy(invoices.By("client"),
	func(i *Invoice) int64 { return i.ClientID },
	func(i *Invoice) int64 { return i.Total })
for _, g := range perClient {
	fmt.Println(g.Key, g.Count, g.Sum)
}
```

### `CountBy`

`func CountBy[T any, K comparable](q Query[T], key func(*T) K) ([]KeyCount[K], error)`

Cuántos registros hay para cada valor de `key`.

```go
perCity, err := goisam.CountBy(clients.By("city"), func(c *Client) string { return c.City })
for _, k := range perCity {
	fmt.Println(k.Key, k.Count)
}
```

## Relaciones

Se explica en [Relacionar tablas](06-relations.md). El campo tiene que tener un `ref` a la otra tabla.

### `Join`

`func Join[L, R any](q Query[L], ref string, to *Store[R]) iter.Seq2[Pair[L, *R], error]`

Cada registro de la consulta con aquel al que se refiere su campo `ref`. `Right` solo es `nil` si lo es el campo.

```go
for p, err := range goisam.Join(invoices.By("").Limit(20), "client", clients) {
	if err != nil {
		return err
	}
	fmt.Println(p.Left.ID, p.Right.Name)
}
```

### `JoinMany`

`func JoinMany[L, R any](q Query[L], from *Store[R], ref string) iter.Seq2[Pair[L, []R], error]`

Cada registro de la consulta con todos los de `from` que se refieren a él.

```go
for p, err := range goisam.JoinMany(clients.By("city").Eq("Girona"), invoices, "client") {
	if err != nil {
		return err
	}
	fmt.Println(p.Left.Name, len(p.Right))
}
```

## Tablas sin estructuras

Se explica en [Tablas sin estructuras](10-dynamic-tables.md). Un registro es un `[]any` con un valor por campo, en orden. Se usan dentro de `db.Update` o `db.View`, con `tx`.

### `Tx.CreateTable`

`func (tx *Tx) CreateTable(d Def) (*Table, error)`

Crea una tabla vacía a partir de un `Def`, con sus `Field`, `Key` e `Index`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	_, err := tx.CreateTable(goisam.Def{
		Name: "readings",
		Fields: []goisam.Field{
			{Name: "id", Kind: goisam.Int64, Serial: true},
			{Name: "sensor", Kind: goisam.String},
			{Name: "degrees", Kind: goisam.Float64, Nullable: true},
		},
		Key:     []goisam.KeyField{{Name: "id"}},
		Indexes: []goisam.Index{{Name: "sensor", Fields: []goisam.KeyField{{Name: "sensor"}}}},
	})
	return err
})
```

### `Tx.Table`

`func (tx *Tx) Table(name string) (*Table, error)`

Abre una tabla, o da `ErrNoTable`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	fmt.Println(t.Columns())
	return nil
})
```

### `Tx.Tables`

`func (tx *Tx) Tables() ([]string, error)`

Los nombres de todas las tablas, ordenados.

```go
err := db.Update(func(tx *goisam.Tx) error {
	names, err := tx.Tables()
	fmt.Println(names)
	return err
})
```

### `Tx.DropTable`

`func (tx *Tx) DropTable(name string) error`

Elimina una tabla con todos sus datos. Si otra se refiere a ella, `ErrInUse`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	return tx.DropTable("readings")
})
```

### `Tx.RenameTable`

`func (tx *Tx) RenameTable(old, name string) error`

Cambia el nombre de una tabla sin tocar sus datos. También cambian los `ref` de las tablas que se refieren a ella.

```go
err := db.Update(func(tx *goisam.Tx) error {
	return tx.RenameTable("readings", "measures")
})
```

### `MaxName`

`const MaxName = 64`

La longitud máxima, en bytes, del nombre de una tabla, un campo o un índice: 64. Uno más largo da `ErrSchema`.

```go
name := "readings"
if len(name) > goisam.MaxName {
	return errors.New("the name is too long")
}
```

### `Table.Insert`

`func (t *Table) Insert(row ...any) error`

Añade un registro. Un `nil` en el campo `Serial` toma el número siguiente.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Insert(nil, "kitchen", 21.5)
})
```

### `Table.InsertSerial`

`func (t *Table) InsertSerial(row ...any) (int64, error)`

Como `Insert`, y devuelve el número que ha tomado el campo `Serial`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	id, err := t.InsertSerial(nil, "kitchen", 21.5)
	fmt.Println(id)
	return err
})
```

### `Table.Get`

`func (t *Table) Get(pk ...any) ([]any, error)`

El registro con esta clave primaria, o `ErrNotFound`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	row, err := t.Get(int64(1))
	fmt.Println(row...)
	return err
})
```

### `Table.Update`

`func (t *Table) Update(row ...any) error`

Sustituye el registro con la misma clave primaria, o da `ErrNotFound`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Update(int64(1), "kitchen", 22.0)
})
```

### `Table.Upsert`

`func (t *Table) Upsert(row ...any) error`

Inserta el registro o sustituye el que tiene la misma clave primaria.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Upsert(int64(1), "kitchen", 22.0)
})
```

### `Table.Delete`

`func (t *Table) Delete(pk ...any) error`

Borra el registro con esta clave primaria, o da `ErrNotFound`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Delete(int64(1))
})
```

### `Table.DeleteAll`

`func (t *Table) DeleteAll(pks ...[]any) error`

Borra varios registros a la vez, o ninguno. Pueden referirse unos a otros.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DeleteAll([]any{int64(1)}, []any{int64(2)})
})
```

### `Table.Clear`

`func (t *Table) Clear() error`

Borra todos los registros a la vez, sin leerlos. Si registros de otra tabla se refieren a ellos, `ErrInUse`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Clear()
})
```

### `Table.Columns`

`func (t *Table) Columns() []string`

Los nombres de los campos, en el orden de los registros.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	fmt.Println(t.Columns()) // [id sensor degrees]
	return nil
})
```

### `Table.Def`

`func (t *Table) Def() (Def, error)`

Toda la definición: campos, clave e índices.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	d, err := t.Def()
	for _, ix := range d.Indexes {
		fmt.Println(ix.Name, ix.Unique)
	}
	return err
})
```

### `Table.AddField`

`func (t *Table) AddField(f Field) error`

Añade un campo al final, sin reescribir ningún registro. Si no es `Nullable`, necesita un `Default`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AddField(goisam.Field{Name: "valid", Kind: goisam.Bool, Default: true})
})
```

### `Table.DropField`

`func (t *Table) DropField(name string) error`

Quita un campo que no está en ninguna clave. Los campos de después cambian de posición.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DropField("valid")
})
```

### `Table.RenameField`

`func (t *Table) RenameField(old, name string) error`

Cambia el nombre de un campo sin tocar los datos.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.RenameField("degrees", "celsius")
})
```

### `Table.AddIndex`

`func (t *Table) AddIndex(d Index) error`

Crea un índice y lo rellena. En uno `Unique` con valores repetidos, `ErrDuplicate`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AddIndex(goisam.Index{Name: "degrees", Fields: []goisam.KeyField{{Name: "degrees", Desc: true}}})
})
```

### `Table.DropIndex`

`func (t *Table) DropIndex(name string) error`

Elimina un índice.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DropIndex("degrees")
})
```

### `Table.RenameIndex`

`func (t *Table) RenameIndex(old, name string) error`

Cambia el nombre de un índice, sin rehacerlo.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.RenameIndex("sensor", "by_sensor")
})
```

### `Table.AddRef`

`func (t *Table) AddRef(field, target string, cascade bool) error`

Hace que un campo tenga que tener la clave primaria de un registro de `target`. Si alguno no la tiene, `ErrNoRef`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AddRef("sensor", "sensors", false)
})
```

### `Table.DropRef`

`func (t *Table) DropRef(field string) error`

Quita la referencia de un campo. Los valores no cambian.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DropRef("sensor")
})
```

### `Table.SetTime`

`func (t *Table) SetTime(field string, isTime bool) error`

Dice si un campo `Int64` es una fecha, en microsegundos desde 1970. Los valores no cambian: es para quien los
muestra. `Store` lo hace solo con los campos `time.Time`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("events")
	if err != nil {
		return err
	}
	return t.SetTime("at", true)
})
```

### `Table.LastSerial`

`func (t *Table) LastSerial() int64`

El último número del campo `Serial`, o 0.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	fmt.Println(t.LastSerial())
	return nil
})
```

### `Table.AdvanceSerial`

`func (t *Table) AdvanceSerial(n int64) error`

Hace que la numeración continúe después de `n`. No va nunca hacia atrás.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AdvanceSerial(1000) // el siguiente será el 1001
})
```

### `Table.Cursor`

`func (t *Table) Cursor(index string) (*Cursor, error)`

Un cursor sobre un índice (`""` = clave primaria), sin posición. Mira [Cursores](#cursores).

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
		row, err := c.Row()
		if err != nil {
			return err
		}
		fmt.Println(row...)
	}
	return c.Err()
})
```

## Cursores

Un `Cursor` recorre una tabla en el orden de un índice. Los métodos que lo mueven devuelven `false` si allí no hay ningún registro, porque es el final o por un error: después del bucle, mira `Err`. En los ejemplos, `c` viene de `t.Cursor("sensor")`, como en [`Table.Cursor`](#tablecursor).

### `Cursor.First`

`func (c *Cursor) First() bool`

Va al primer registro.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
		// todos, desde el primero
	}
	return c.Err()
})
```

### `Cursor.Last`

`func (c *Cursor) Last() bool`

Va al último registro.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Last(); ok; ok = c.Prev() {
		// todos, al revés
	}
	return c.Err()
})
```

### `Cursor.Next`

`func (c *Cursor) Next() bool`

Pasa al registro siguiente.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.First() && c.Next() {
		row, err := c.Row() // el segundo
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.Prev`

`func (c *Cursor) Prev() bool`

Pasa al registro anterior.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.Last() && c.Prev() {
		row, err := c.Row() // el penúltimo
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.Seek`

`func (c *Cursor) Seek(vals ...any) bool`

Va al primer registro que coincide con `vals` o que va después.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Seek("kitchen"); ok && c.Matches("kitchen"); ok = c.Next() {
		// los de la cocina
	}
	return c.Err()
})
```

### `Cursor.SeekGT`

`func (c *Cursor) SeekGT(vals ...any) bool`

Va al primer registro después de todos los que coinciden con `vals`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.SeekGT("kitchen") {
		row, err := c.Row() // el primer sensor después de la cocina
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.SeekLE`

`func (c *Cursor) SeekLE(vals ...any) bool`

Va al último registro que coincide con `vals` o que va antes.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.SeekLE("kitchen"); ok; ok = c.Prev() {
		// la cocina y los anteriores, al revés
	}
	return c.Err()
})
```

### `Cursor.SeekLT`

`func (c *Cursor) SeekLT(vals ...any) bool`

Va al último registro antes de todos los que coinciden con `vals`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.SeekLT("kitchen") {
		row, err := c.Row() // el último sensor antes de la cocina
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.Valid`

`func (c *Cursor) Valid() bool`

Si el cursor está sobre un registro.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	c.Seek("kitchen")
	fmt.Println(c.Valid())
	return c.Err()
})
```

### `Cursor.Row`

`func (c *Cursor) Row() ([]any, error)`

Lee el registro actual.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.First() {
		row, err := c.Row()
		if err != nil {
			return err
		}
		fmt.Println(row...)
	}
	return c.Err()
})
```

### `Cursor.Key`

`func (c *Cursor) Key() ([]any, error)`

Los valores de la clave actual sin leer el registro, que es más rápido. En un índice, los campos indexados y después la clave primaria.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
		key, err := c.Key()
		if err != nil {
			return err
		}
		fmt.Println(key...) // sensor e id
	}
	return c.Err()
})
```

### `Cursor.Matches`

`func (c *Cursor) Matches(vals ...any) bool`

Si los primeros campos de la clave actual son exactamente `vals`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Seek("kitchen"); ok && c.Matches("kitchen"); ok = c.Next() {
	}
	return c.Err()
})
```

### `Cursor.Compare`

`func (c *Cursor) Compare(vals ...any) (int, error)`

Compara la clave actual con `vals`: negativo si va antes, 0 si coincide y positivo si va después.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Seek("b"); ok; ok = c.Next() {
		if d, err := c.Compare("m"); err != nil || d > 0 {
			return err // de "b" a "m"
		}
	}
	return c.Err()
})
```

### `Cursor.Err`

`func (c *Cursor) Err() error`

El error de la última operación. Llegar al final no es un error.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
	}
	if err := c.Err(); err != nil {
		return err
	}
	return nil
})
```

### `Prefix`

`type Prefix string`

El principio de una cadena, para buscar con un cursor.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	p := goisam.Prefix("kit")
	for ok := c.Seek(p); ok && c.Matches(p); ok = c.Next() {
		// los sensores que empiezan por "kit"
	}
	return c.Err()
})
```

## Errores

Todos los errores, con lo que quieren decir, están en [Errores y límites](08-errors.md). Se comprueban con `errors.Is`.

### `ConflictError`

`type ConflictError struct`

Con `ErrDuplicate`, `ErrNoRef` y `ErrInUse`, qué tabla y qué campos lo han causado.

```go
err := clients.Delete(7)
var c *goisam.ConflictError
if errors.As(err, &c) {
	fmt.Println(c.Table, c.Fields, c.Ref) // invoices [client] clients
}
```

Vuelve a [la guía](README.md).
