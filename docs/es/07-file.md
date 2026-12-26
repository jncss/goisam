# 7. El fichero

[English](../en/07-file.md) · [Català](../ca/07-file.md) · **Español**

Toda la base de datos está en un solo fichero. El nombre y la extensión son los que quieras.

## Abrir y cerrar

```go
db, err := goisam.Open("data.db", nil)
if err != nil {
	return err
}
defer db.Close()
```

Ábrelo una vez al empezar el programa. Abrirlo y cerrarlo para cada operación
es mucho más lento.

Si el programa acaba sin llamar a `Close`, o se corta de golpe, no pasa nada: el
fichero queda como en el último commit, y no hace falta ninguna recuperación.

## Opciones

```go
db, err := goisam.Open("data.db", &goisam.Options{
	MustExist:   true,
	BusyTimeout: time.Minute,
})
```

| Opción | Por defecto | Qué hace |
|---|---|---|
| `MustExist` | `false` | Da error si el fichero, o [una tabla](#mustexist), no existe, en lugar de crearlo |
| `ReadOnly` | `false` | Lo abre solo para leer: lo que escriba da `ErrReadOnly` |
| `Shared` | `false` | Permite que otros procesos lo abran a la vez |
| `BusyTimeout` | 30 s | Cuánto espera un `Update` a que acabe otro (negativo = sin límite) |
| `CachePages` | 32 MB | Páginas que se guardan en memoria para leer. Se pone en páginas: con las de 4 kB, 8192 |
| `TxPages` | 64 MB | Páginas modificadas que un `Update` tiene en memoria antes de irlas escribiendo |
| `FileMode` | `0600` | Permisos al crearlo |
| `PageSize` | 4096 | Tamaño de página al crearlo. Casi nunca hay que tocarlo |
| `SyncEvery` | `0` | Los `Update` no esperan al disco: [llegan a él juntos](#syncevery), como mucho al cabo de este tiempo, aproximadamente |
| `Logger` | `nil` | Dónde se avisa de [lo que va lento](#logger), y en seguida si el disco falla |
| `SlowTx` | 1 s | Cuánto tiene que tardar un `Update` o un `View` para que se avise a `Logger` (negativo = nunca) |
| `NoSync` | `false` | No espera al disco. Solo para [tests](09-recipes.md#tests) |

Con `NoSync`, un corte de corriente puede estropear el fichero entero, no solo perder los
últimos cambios.

Con `ReadOnly`, el fichero no se crea si no existe, y nada puede escribir en él, ni por error.
Sirve para una copia de seguridad que has restaurado, un fichero en un disco donde no se puede
escribir, o un programa que solo consulta. `OpenStore` y `OpenAll` funcionan si las tablas ya
encajan con las estructuras. Sin `Shared`, nadie más puede abrir el fichero mientras tanto;
para leer al lado de un programa que escribe en él, añade `Shared`. La herramienta `goisam` lo
abre así para `show`, `check`, `dump`, `compact` y `backup`.

### `MustExist`

Con `MustExist` no se crea ni el fichero ni las tablas. Sirve para estar seguro de que un fichero es
el que esperas, como una copia de seguridad que alguien te acaba de dar:

```go
db, err := goisam.Open("restored.db", &goisam.Options{MustExist: true})
if err != nil {
	return err
}
defer db.Close()
shop, err := goisam.OpenAll[Shop](db)
if errors.Is(err, goisam.ErrNoTable) {
	return errors.New("this is not a database of the shop")
}
```

- Si falta una tabla, `OpenStore` y `OpenAll` dan `ErrNoTable`, con su nombre, y no cambian nada.
- Las tablas que están [se adaptan](02-structs.md#cambiar-la-estructura-más-adelante) a tus
  estructuras como siempre, también con `was`. Para no cambiar nada de nada, usa `ReadOnly`.
- **Si más adelante añades una tabla al programa, con `MustExist` no se creará.** El fichero con el
  que el programa trabaja cada día, ábrelo sin `MustExist`.
- `tx.CreateTable` y `db.Load` sí que crean tablas.

### `SyncEvery`

Normalmente cada `Update` espera a que sus datos estén en el disco. Con `SyncEvery` vuelve en
seguida, y lo que se ha confirmado llega junto al disco, como mucho al cabo de este tiempo,
aproximadamente:

```go
db, err := goisam.Open("data.db", &goisam.Options{SyncEvery: 100 * time.Millisecond})
```

Con cambios pequeños es unas 100 veces más rápido: aquí están [las cifras](#velocidad). A cambio:

- **Si el programa muere o se va la luz, se pierden los últimos cambios**: con 100 ms, los de la
  última décima de segundo, más o menos, y algunos más si el disco es lento.
- **El fichero no se estropea.** Queda como después de uno de los `Update` anteriores, entero: nunca
  hay medio, ni ninguno sin los que había antes.
- `Close` lo espera todo, y por eso un programa que acaba bien no pierde nada. Asegúrate de que se
  llame también cuando el programa se para con una señal.
- Los demás ven cada cambio en seguida, antes de que esté en el disco.
- El fichero puede ocupar más, porque lo que hay en el disco no se reutiliza hasta la vez siguiente.
- Si el disco falla, los `Update` que ya habían vuelto no se enteran, pero [`Logger`](#logger) sí. `Sync`, `Close` y los `Update`
  siguientes dan [`ErrFailed`](08-errors.md#problemas-con-el-disco).
- Si se escriben 64 MB antes de ese tiempo, el `Update` que llega a ellos espera al disco.
- No se puede usar con `Shared`. Con `ReadOnly`, con `NoSync` y en memoria no cambia nada.

Para un cambio que no se puede perder, como un pago, espera con `Sync`:

```go
if err := clients.Insert(&Client{Name: "Anna"}); err != nil {
	return err
}
if err := db.Sync(); err != nil { // ahora está en el disco, con todo lo anterior
	return err
}
```

### `Logger`

Con un `Logger`, goisam escribe una línea para cada `Update` o `View` que tarda más de `SlowTx`,
también los que hacen por su cuenta un `Store` o una consulta. Dice qué línea de tu programa lo ha hecho:

```go
db, err := goisam.Open("data.db", &goisam.Options{
	Logger: slog.Default(),
	SlowTx: 500 * time.Millisecond,
})
```

```text
WARN goisam: slow Update at=shop/web.go:88 total=901ms wait=0s run=901ms commit=0s
WARN goisam: slow Update at=shop/shop.go:243 total=907ms wait=901ms run=0s commit=6ms
```

En un `Update` también dice dónde se ha ido el tiempo. Aquí el segundo no era lento: esperaba al
primero.

| Si es alto | Quiere decir | Qué hacer |
|---|---|---|
| `wait` | Otro `Update` tenía el turno | Busca el que tiene el `run` alto, y hazlo más corto |
| `run` | Tu función tarda | Mira con [`Explain`](04-queries.md#consultas-lentas) si falta un índice |
| `commit` | El disco es lento, o hay mucho que escribir | Agrupa las escrituras, o [`SyncEvery`](#syncevery) |

- Si ha acabado con un error, también está, en `err`.
- Un `View` que recorre una consulta incluye lo que tu bucle hace con cada registro.
- De `CheckContext`, `CopyTo` y `Backup` no se avisa: ya se espera que tarden.
- Si el disco falla, se escribe un error en seguida. Con `SyncEvery` es la única manera de saberlo
  antes del próximo `Update`.
- Tu gestor de `slog` no puede usar la misma base de datos.

[`DB.Stats`](12-reference.md#dbstats) cuenta lo que se ha hecho desde que se abrió el fichero:
lecturas, escrituras, cuánto han esperado el turno (`TurnWait`) y el disco (`SyncTime`), y cuántas han
dado `ErrBusy`. `OldestRead` descubre un `View` que no acaba nunca, y que hace crecer el fichero. Para
verlo desde fuera basta con `expvar`:

```go
s := db.Stats()
if s.OldestRead > time.Minute {
	log.Printf("%d reads open, the oldest one for %v", s.OpenReads, s.OldestRead)
}
expvar.Publish("goisam", expvar.Func(func() any { return db.Stats() })) // in /debug/vars
```

## En memoria

`OpenMemory` crea una base de datos vacía sin ningún fichero. Sirve para
[tests](09-recipes.md#tests) y para datos temporales en los que quieras buscar con índices:

```go
db, err := goisam.OpenMemory(nil)
if err != nil {
	return err
}
defer db.Close() // aquí se pierden todos los datos
```

- Todo funciona igual: tablas, índices, transacciones y varias goroutines a la vez.
- Cada llamada da una base de datos diferente. Pasa `db` a quien la tenga que usar.
- Tiene que caber toda en la memoria, y la memoria de lo que borres se reaprovecha, pero no se
  devuelve hasta el `Close`.
- Para conservarla, `CopyTo`, `Backup` y `Dump` la guardan en un fichero, como cualquier otra.
- `Shared`, `ReadOnly` y `MustExist` necesitan un fichero: con ellos devuelve un error.

También puede empezar con datos. `RestoreMemory` abre una copia de seguridad sin escribir nada en
el disco ni cambiar la copia. Sirve para consultarla, o para probar algo con datos reales:

```go
db, err := goisam.RestoreMemory("backups/data-20261231-235959Z.db.gz", nil)
```

Y `db.Load` carga lo que ha escrito [`dump`](#la-herramienta-goisam), en esta base de datos o en
cualquier otra que esté abierta:

```go
f, err := os.Open("data.json")
if err != nil {
	return err
}
defer f.Close()
_, err = db.Load(f)
```

## Varios procesos

Normalmente, si otro proceso tiene el fichero abierto, `Open` da `ErrLocked`. Para que
varios procesos lo compartan, **todos** lo tienen que abrir con `Shared`:

```go
db, err := goisam.Open("data.db", &goisam.Options{Shared: true})
```

Todo funciona igual que con varias goroutines: escribe un proceso a la vez, y los
que leen no esperan a nadie. Si un proceso muere a media escritura, los demás
continúan desde el último commit.

- Funciona en Linux, macOS, Windows y BSD. En los demás sistemas, `Open` da `ErrNoShared`.
- Todos los procesos tienen que estar en la misma máquina. No sirve en discos de red.
- Aparece un fichero `data.db-readers`. No lo borres mientras algún proceso tenga la
  base de datos abierta. Si se borra, o se cambia el nombre de la base de datos, mientras se usa,
  `Open` da `ErrLocked` hasta que todos los procesos la cierren. Un enlace simbólico a la base
  de datos funciona; un enlace duro, no.
- Cada transacción cuesta unos microsegundos más.

## Copias de seguridad

```go
name, err := db.Backup("backups", &goisam.BackupOptions{Keep: 30})
if err != nil {
	return err
}
fmt.Println("backup made:", name) // backups/data-20261231-235959Z.db.gz
```

`Backup` hace una copia en la carpeta, **la comprueba entera**, la comprime con gzip y
deja solo las 30 más nuevas. Con `nil` en lugar de las opciones no borra ninguna. No detiene las escrituras, y la copia es del momento
en que se llama. Con un fichero de 2 GB tarda entre uno y dos minutos.

- La carpeta tiene que existir. No la crea porque, si estuviera en un disco que no está
  montado, las copias irían a parar a otro sitio sin avisar.
- La fecha del nombre está en UTC.
- Con `db.BackupContext` se puede detener, por ejemplo cuando el programa se cierra: entonces no hay
  copia nueva, y no se borra ninguna. Con `goisam backup`, pulsa Ctrl-C.
- Mientras se hace, en la carpeta tiene que caber también la copia sin comprimir.
- Si la copia falla, no queda nada de ella y las antiguas no se tocan. Si el error es
  `ErrCorrupt`, seguramente lo que está dañado es el original: no borres ninguna copia.
- Solo borra ficheros con el nombre de esta base de datos. Si tienes dos que se
  llaman igual, ponlas en carpetas diferentes.
- Una copia en el mismo disco no sirve de nada si se estropea el disco.

Para hacer una cada día, el [ejemplo de la tienda](../../examples/shop/main.go) lo hace con
la función `makeBackups`. También está la orden `goisam backup data.db backups 30`, para
ponerla en el `cron`, pero **si el programa está en marcha solo funciona si abre el fichero
con `Shared`**.

`db.CopyTo(nombre)` hace solo la copia, con el nombre que quieras y sin comprobarla. No
sobrescribe nunca ningún fichero.

**No copies el fichero con `cp` mientras un programa escribe en él**: la copia podría salir
mezclada.

### Restaurar

Para volver a una copia, detén todos los programas que usen el fichero y, entonces:

```
mv data.db data-broken.db
goisam restore backups/data-20261231-235959Z.db.gz data.db
```

Desde un programa, con la base de datos cerrada, es `goisam.Restore(backup, "data.db")`.
Comprueba toda la copia y no sobrescribe nunca nada: por eso hay que cambiar antes el
nombre del fichero antiguo.

Para consultar una copia sin volver a ella, ábrela [en memoria](#en-memoria) con
`goisam.RestoreMemory`, o restáurala con otro nombre. Como es gzip,
también se puede descomprimir con `gunzip`.

### Recuperar un fichero dañado

Si hay una copia de seguridad reciente, casi siempre es mejor restaurarla. `recover` es para cuando no
hay ninguna, o para salvar lo que se añadió después:

```
$ goisam recover data.db new.db
clients: 1498 records saved
  2 records are missing:
    id=41
    id=42
invoices: 9120 records saved
1 page cannot be read: 377
incomplete: new.db has all that could be saved
```

- No toca el fichero dañado: escribe uno nuevo, con los índices nuevos, y lo comprueba. Guarda el viejo
  de todos modos. Ningún programa puede tenerlo abierto.
- Solo se pierden los registros que estaban en las páginas que no se pueden leer. Si la tabla tiene
  índices, dicen cuáles son; si no tiene, dice entre qué claves podría haber más.
- Lo que no se puede leer se busca tal como era antes del último cambio del fichero, y lo dice: esos
  registros pueden no estar al día.
- Si se pierde un registro al que se refieren otros, estos se conservan y se quita el `ref` de la
  tabla. Con `OpenStore` o `OpenAll` habrá que arreglarlo antes, porque lo volverían a poner y darían
  `ErrNoRef`.
- Si se daña un valor grande, se pierde todo el registro. Si lo que se daña es la definición de una
  tabla, se puede perder toda la tabla.
- Con las dos páginas meta dañadas, al principio del fichero, no se puede recuperar nada.

## Espacio

El fichero no encoge cuando borras registros: el espacio se reutiliza. Para
recuperarlo, haz una copia compacta con `CopyTo` o con `goisam compact`, y
sustituye el original con el programa parado.

## La herramienta `goisam`

```
go install github.com/jncss/goisam/cmd/goisam@latest
```

| Orden | Qué hace |
|---|---|
| `goisam show data.db` | Enseña las tablas: campos, índices y cuántos registros |
| `goisam show data.db clients` | Enseña los registros de una tabla, en columnas |
| `goisam check data.db` | Comprueba todo el fichero, y dice la versión de su formato |
| `goisam dump data.db` | Escribe todas las tablas en JSON, un registro por línea |
| `goisam dump data.db clients` | Solo una tabla |
| `goisam load new.db data.json` | Carga lo que ha escrito `dump` |
| `goisam compact data.db new.db` | Hace una copia sin espacio libre |
| `goisam drop data.db logs` | Elimina la tabla `logs` con todos sus registros. No se puede deshacer |
| `goisam clear data.db logs` | Borra todos los registros de `logs`, y deja la tabla vacía |
| `goisam rename data.db customers clients` | Cambia el nombre de una tabla, y los `ref` que apuntan a ella |
| `goisam struct data.db` | Escribe las [estructuras de Go](#generar-las-estructuras) de las tablas |
| `goisam backup data.db backups 30` | Hace una [copia de seguridad](#copias-de-seguridad) y conserva las 30 más nuevas |
| `goisam restore backups/data-….db.gz new.db` | [Recupera la base de datos](#restaurar) de una copia |
| `goisam recover data.db new.db` | [Salva lo que puede](#recuperar-un-fichero-dañado) de un fichero dañado |
| `goisam upgrade old.db new.db` | Convierte un fichero de la [versión anterior del formato](11-file-format.md#versiones-del-formato) |

### Ver los datos

```
$ goisam show data.db clients city=Vic
id  name         email              city
──  ───────────  ─────────────────  ────
 1  Anna Puig    anna@example.com   Vic
 3  Marta Serra  marta@example.com  Vic

2 records
```

| Para ver | |
|---|---|
| Las cinco últimas facturas, desde el final | `goisam show data.db invoices -r -n 5` |
| Las de un día | `goisam show data.db invoices date~2026-12-31` |
| Un registro entero, sin acortar nada | `goisam show data.db clients id=2` |
| Los que contienen un texto, sin mirar acentos ni mayúsculas | `goisam show data.db clients name~puig` |
| Los que no tienen correo | `goisam show data.db clients email=NULL` |
| Todos, ordenados por un índice | `goisam show data.db clients -i name -n 0` |

- Si no se dice nada más, enseña 20.
- `campo=valor` usa un índice si hay alguno que empiece por el campo. `campo~texto` tiene
  que mirar todos los registros.
- Si un valor tiene espacios, ponlo entre comillas: `"name=Anna Puig"`.
- Las fechas se guardan como números, y la herramienta no sabe qué campos lo son: por eso
  hace falta `-t`. Salen en UTC.
- Solo lee. Como las demás órdenes, si un programa tiene el fichero abierto solo
  funciona si lo abre con `Shared`.

Para procesar los datos con otro programa, usa `dump`.

### Exportar e importar

`load` crea el fichero y las tablas que falten. Si una tabla ya existe, tiene que tener la
misma definición, y se le añaden los registros. Si hay algún error, dice en qué
línea está y no carga nada.

`dump` empieza con una línea `{"dump":{"format":1}}` y acaba con otra que dice cuántas tablas
y registros tiene, `{"end":{"tables":2,"records":358}}`. Si un fichero se ha cortado, `load` se da
cuenta y no carga nada. Sin estas líneas, como en un fichero escrito a mano o por goisam 0.12 o
anterior, carga todo lo que hay. Un fichero nuevo queda compacto, como el de `compact`.

Desde un programa, son `db.Dump(w)` y `goisam.Load(path, r)`, o `db.Load(r)` si la base de datos
ya está abierta: ver
[la referencia](12-reference.md#dbdump).

Para comprobar el fichero desde un programa está `db.Check()`.

### Generar las estructuras

Si tienes un fichero pero no el programa que lo ha hecho, `struct` escribe las estructuras de Go
de sus tablas, con las etiquetas que las hacen, y la estructura para
[`OpenAll`](05-transactions.md#sin-with-openall):

```
$ goisam struct data.db > tables.go
```

```
// Client is a record of the table "clients".
type Client struct {
	ID    int64     `goisam:"id,key,serial"`
	Name  string    `goisam:"name,index:text"`
	City  *string   `goisam:"city,index"`
	Since time.Time `goisam:"since"`
}

// Data has all the tables. Open it with goisam.OpenAll[Data](db).
type Data struct {
	goisam.Tables[Data]
	Clients *goisam.Store[Client] `goisam:"clients"`
}
```

- Las estructuras abren el fichero sin cambiar nada. Puedes cambiar el nombre de los tipos y de
  los campos, pero no las etiquetas.
- El fichero no guarda cuáles eran los tipos de Go. Los enteros son `int64` o `uint64`, y los
  decimales `float64`. Si todos los valores de un texto son JSON, escribe `json.RawMessage` con
  `json`, y un comentario lo dice: revísalo. Las fechas están apuntadas en el fichero; si es de
  antes de la 0.18 y ningún programa lo ha abierto desde entonces, se adivinan del mismo modo.
- `-typed` también escribe métodos con tipos, que el compilador comprueba: `shop.Client(7)` en
  lugar de `shop.Clients.Get(7)`, `shop.ClientsByCity("Vic")`, `shop.InvoiceClient(&inv)` y
  `shop.ClientInvoices(7)` para las referencias, y constantes con los nombres de las tablas y de
  los índices.
- `-package` da el nombre del paquete (`main`), y `-name` el de la estructura con todas las
  tablas (el del fichero: `Data` para `data.db`).

## Velocidad

Cada commit espera a que los datos estén de verdad en el disco, y eso cuesta unos
milisegundos. Todo lo demás cuesta microsegundos. Por tanto, **agrupa las
escrituras**, o usa [`SyncEvery`](#syncevery) si puedes perder las últimas:

| Operación | Registros por segundo |
|---|---|
| Insertar, 1 por commit | de 120 a 370 |
| Lo mismo, desde 8 y desde 32 [goroutines a la vez](05-transactions.md#goroutines) | de 330 a 590, y de 1.700 a 1.900 |
| Insertar, 1 por commit, con `SyncEvery` de 100 ms | 25.000 |
| Insertar, 100 por commit | 30.000 |
| Insertar, 200.000 en un commit | 440.000 |
| `Get` aleatorio | 780.000 |
| Recorrer toda la tabla | 3.900.000 |

Medido con un SSD NVMe, registros pequeños y un índice. Para repetirlo en tu disco:
`TMPDIR=$HOME go test -run xxx -bench Disk .`

Otros consejos:

- Para cargar millones de registros, haz un commit cada 10.000 o así: una
  transacción muy grande deja a todos los demás esperando para escribir.
- Muchas lecturas seguidas van mejor dentro de un solo `View`.
- Cada índice hace más lentas las escrituras. No pongas los que no uses.
- Insertar en el orden de la clave primaria, como pasa con `serial`, es más rápido y
  ocupa menos.

## Ficheros grandes

Medido con clientes, facturas y líneas, cuatro índices y escribiendo unos 10.000
registros por commit:

| | 5 millones de registros | 25 millones |
|---|---|---|
| Tamaño del fichero | 0,4 GB | 2 GB |
| Insertar, por registro, al final | 8 µs | 12 µs |
| `Get` aleatorio | 2 µs | 4 µs |
| Encontrar las 10 facturas de un cliente | 13 µs | 24 µs |
| Cambiar un registro, con su commit | 12 ms | 11 ms |
| Añadir un índice a 4 y a 20 millones de líneas | 3 s | 16 s |
| `Check` | 12 s | 94 s |
| `CopyTo` | 4 s | 24 s |

Estas lecturas salen de la memoria del sistema operativo. La primera vez, o si el fichero
no cabe en ella, hay que sumar el acceso al disco: con 25 millones, un `Get` tardaba 24 µs.

- **La memoria no depende del fichero.** Con 25 millones de registros, el programa usa
  entre 50 y 90 MB. Un `Update` muy grande no llena más: cuando ha modificado
  `TxPages` páginas, las va escribiendo en el fichero, y no se ven hasta que se confirma.
  Añadir un índice a 20 millones de registros necesitó 270 MB.
- **Los borrados muy grandes sí que la necesitan**, porque hay que saber todo lo que
  tiene que caer antes de empezar: 560 MB para 2,5 millones de registros. Con menos
  memoria, hazlo por trozos, por ejemplo con `From` y `To`. Es más lento, y si se
  corta a medias, los trozos hechos quedan borrados.
- Si te sobra memoria, subir `TxPages` puede hacer más rápidos los `Update` muy grandes.
- Pon los índices desde el principio, si ya sabes que los querrás.
- El fichero no encoge nunca: el espacio borrado se reutiliza. Con mucho espacio
  libre, cada commit es más lento; `goisam compact` lo arregla.
- `CachePages` ayuda si caben ahí los datos que más usas: leer una página de la memoria del
  sistema operativo cuesta cerca de 1 µs. Con un fichero de 33 MB, buscar las 10 facturas de un
  cliente tarda 22 µs con 8 MB y 10 µs con los 32 MB por defecto. Con un fichero de 2 GB no se
  nota. Go puede llegar a ocupar cerca del doble de esa memoria; para gastar menos, bájala.

Para repetirlo: `GOISAM_VOLUME=100000 TMPDIR=$HOME go test -run Volume -v -timeout 2h .`

Siguiente: [Errores y límites](08-errors.md).
