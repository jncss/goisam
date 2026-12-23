# 11. Arquitectura y formato del fichero

[English](../en/11-file-format.md) · [Català](../ca/11-file-format.md) · **Español**

Cómo funciona goisam por dentro y qué quiere decir cada byte del fichero. No necesitas nada de esto
para usarlo: es para quien tenga curiosidad, para quien quiera leer el fichero con otro programa, o
para quien quiera saber qué puede esperar de él. Para modificar el código, mira también
[DESIGN.md](../../DESIGN.md) (en inglés).

## Las capas

Cada capa solo conoce las de debajo, y es un paquete de Go aparte, en `internal/` salvo
`goisam`: pueden cambiar sin aviso, y no se pueden importar desde fuera.

```text
goisam     Store, Query, Tables, Tx
  table      catalog, tables, indexes, references
    record     a record  <-> bytes
    keyenc     a key     <-> bytes that sort
    btree      sorted key -> value trees
      pager      pages, transactions, checksums
        file       data.db
```

| Paquete | Qué hace |
|---|---|
| `goisam` | Convierte las estructuras en registros y al revés, y da las consultas y las transacciones |
| `table` | Sabe qué tablas hay, mantiene sus índices al día y comprueba los `unique` y los `ref` |
| `record` | Escribe los valores de un registro en bytes |
| `keyenc` | Escribe una clave de modo que, al comparar sus bytes, salga el orden de los valores |
| `btree` | Guarda parejas de clave y valor ordenadas, en tantos árboles como haga falta |
| `pager` | Lee y escribe páginas, y hace que cada transacción sea todo o nada |

Por ejemplo, `clients.Insert(&c)` hace esto:

- `goisam` saca los valores de la estructura, según los tags.
- `table` comprueba que no se repita la clave primaria ni ningún valor `unique`, y que los `ref`
  existan.
- `record` y `keyenc` convierten el registro y sus claves en bytes.
- `btree` pone el registro en el árbol de la tabla, y una entrada en el de cada índice.
- `pager` escribe las páginas modificadas y confirma la transacción.

## El fichero

Es una secuencia de páginas del mismo tamaño, 4096 bytes si no se elige otro al crearlo: una potencia
de 2 entre 512 y 65536. La página `n` empieza en el byte `n × tamaño`. Este es el fichero del
[ejemplo del final](#un-fichero-de-verdad):

```text
page      0       1       2       3       4       5       6       7       8
       +-------+-------+-------+-------+-------+-------+-------+-------+-------+
       | meta  | meta  | (old) | (old) | free  | table | index |catalog| (free)|
       | tx 2  | tx 1  |       |       | list  |clients| name  |       |       |
       +-------+-------+-------+-------+-------+-------+-------+-------+-------+
offset 0       4096    8192    12288   16384   20480   24576   28672   32768   36864
```

| Tipo de página | Qué hay |
|---|---|
| Meta | Las páginas 0 y 1, siempre. Es donde empieza todo |
| Hoja, interior y de desbordamiento | Los árboles: el catálogo, las tablas y los índices |
| Lista de libres | Qué páginas se pueden volver a usar |

Todos los números son **little-endian**, excepto en las [claves](#claves). Un número de página ocupa 8
bytes, y 0 quiere decir «ninguna». Todas las páginas menos las meta empiezan con una suma de
comprobación CRC-32C (4 bytes) del número de página, como `u64`, seguido del resto de la página, y el
byte 4 dice de qué tipo es la página. Acaban con el número de la transacción que las ha escrito
(`u64`). Si el disco devuelve otra cosa, o una página dice que se ha escrito después de la
transacción que la lee, leerla da `ErrCorrupt`. En los ficheros de la versión 3, las páginas no
tenían la transacción al final.

### Páginas meta

| Byte | Campo | Tipo | Qué es |
|---|---|---|---|
| 0 | marca | 8 bytes | `GOISAM`, 0 y 1 |
| 8 | versión | `u32` | Versión del formato: 4 |
| 12 | tamaño de página | `u32` | |
| 16 | transacción | `u64` | Número de la última transacción confirmada |
| 24 | raíz | `u64` | Primera página del catálogo |
| 32 | lista de libres | `u64` | Primera página de la lista de libres |
| 40 | páginas | `u64` | Cuántas páginas tiene el fichero |
| 48 | libres | `u64` | Páginas que ya se pueden volver a usar (informativo) |
| 56 | pendientes | `u64` | Páginas liberadas que todavía no (informativo) |
| 64 | páginas de la lista | `u64` | Páginas que ocupa la lista de libres (informativo) |
| 72 | comprobación | `u32` | CRC-32C de los 72 bytes anteriores |
| 76 | compat | `u64` | [Funciones](#funciones) que un goisam más antiguo puede ignorar |
| 84 | ro-compat | `u64` | Funciones con las que un goisam más antiguo solo puede leer |
| 92 | incompat | `u64` | Funciones sin las que el fichero no se puede leer |
| 100 | versión de la aplicación | `u64` | Para el programa; goisam la guarda y no la usa |
| 108 | | 32 bytes | Ceros, para el futuro |
| 140 | comprobación | `u32` | CRC-32C de los bytes 76 a 139 |

Hay dos para que siempre haya una buena. La transacción `n` escribe la página `n % 2`, y al abrir el
fichero vale la que sea correcta y tenga el número de transacción más alto.

## Cómo se guarda una transacción

goisam **no modifica nunca una página que se está usando**. Para cambiar un registro, copia su hoja a
una página libre, cambia la copia, y hace lo mismo con las páginas de encima hasta la raíz. Las
antiguas quedan como estaban. Al confirmar:

- Escribe las páginas nuevas y la lista de libres, y espera a que estén en el disco (`fsync`).
- Escribe la página meta que no se estaba usando, que apunta a la nueva raíz, y vuelve a esperar.

Escribir la página meta es el momento en que la transacción existe. Si se va la luz antes, la otra
página meta todavía lleva al estado anterior, que está intacto; si se va a medias, la suma de
comprobación no cuadra y se usa la otra. Por eso no hay ningún registro de operaciones, ni ninguna
recuperación al abrir el fichero.

Si varias goroutines hacen el commit a la vez, estos dos pasos se dan una sola vez para todas, y con
[`SyncEvery`](07-file.md#syncevery), una sola vez para todas las transacciones desde la vez anterior. Mientras tanto el fichero tiene sus páginas, pero ninguna página
meta lleva a ellas, y por eso pueden faltar números de transacción. El formato es el mismo.

### Leer mientras alguien escribe

Quien lee se queda con la página meta del momento en que ha empezado, y solo sigue páginas a partir de
esa. Como nadie las modifica, no necesita ningún bloqueo: ve los datos tal como eran, aunque mientras
tanto haya mil transacciones.

Las páginas que una transacción deja de usar se liberan, pero solo se reutilizan cuando ya no queda
ningún lector de antes de esa transacción. Por eso un `View` muy largo hace crecer el fichero.

### La lista de libres

| Byte | Campo | Tipo | Qué es |
|---|---|---|---|
| 0 | comprobación | `u32` | |
| 4 | tipo | `u8` | 4 = lista de libres |
| 5 | | 3 bytes | Reservado |
| 8 | siguiente | `u64` | Página siguiente de la lista |
| 16 | grupos | `u32` | Cuántos grupos hay en esta página |
| 20 | | 4 bytes | Reservado |
| 24 | grupos | | Uno detrás de otro |

Cada grupo tiene el número de la transacción que liberó las páginas (`u64`), los bytes que vienen
después (`u32`), y las páginas como tramos de páginas seguidas: para cada uno, cuántas páginas hay
entre el final del anterior y su comienzo, y cuántas tiene, ambos como `uvarint`. Así los miles de
páginas que libera un borrado grande, que suelen ser seguidas, ocupan pocos bytes. La transacción 0
quiere decir que ya no tienen que esperar a nadie.

## Los árboles

Todo está en árboles B+: parejas de clave y valor ordenadas, donde encontrar una quiere decir leer una
página por cada nivel. Con 25 millones de registros suele haber unos 4 niveles. Hay un árbol para el
catálogo, uno para cada tabla y uno para cada índice:

```text
meta.root -> catalog --+-> clients:  primary key -> record
                       |             index name  -> (nothing)
                       +-> invoices: primary key -> record
                                     index date  -> (nothing)
```

Los valores solo están en las hojas. Las páginas interiores dicen en qué página hay que seguir. Una
hoja no sabe cuál tiene al lado: si lo supiera, copiar una obligaría a copiarlas todas.

### Hojas y páginas interiores

```text
0        16                                                    4088 4096
+--------+-------+-------+-----  -----+--------+------+--------+----+
| header | slot0 | slot1 | -->    <-- | cell 1 | hole | cell 0 | tx |
+--------+-------+-------+-----  -----+--------+------+--------+----+
```

| Byte | Campo | Tipo | Qué es |
|---|---|---|---|
| 0 | comprobación | `u32` | |
| 4 | tipo | `u8` | 1 = hoja, 2 = interior |
| 5 | | `u8` | Reservado |
| 6 | celdas | `u16` | Cuántas hay |
| 8 | inicio | `u32` | Dónde está el primer byte de las celdas |
| 12 | en uso | `u32` | Bytes de las celdas, sin los huecos |
| 16 | posiciones | `u16` cada una | Dónde está cada celda, en el orden de las claves |
| 4088 | transacción | `u64` | La que ha escrito la página. Las celdas acaban antes |

Las celdas se escriben desde el final de la página hacia el inicio, y las posiciones al revés. Para
ordenarlas solo se mueven las posiciones. Una celda borrada deja un hueco, que se recupera cuando hace
falta el espacio.

| Celda | Qué tiene |
|---|---|
| Hoja | Longitud de la clave (`u16`), longitud del valor (`u16`), clave y valor |
| Interior | Página (`u64`), longitud de la clave (`u16`) y clave |

En una página interior, cada celda lleva a las claves iguales o mayores que la suya, hasta la de la
celda siguiente. La primera clave siempre está vacía. No son claves enteras: solo el trozo del
principio que hace falta para distinguir un lado del otro.

### Valores grandes

Si la clave y el valor ocupan más de un cuarto de página más 32 bytes (1056 bytes con páginas de 4096),
el valor va a páginas de desbordamiento. En la celda, el bit más alto de la longitud es 1, y en lugar
del valor están su longitud total (`u32`) y la primera página (`u64`).

| Byte | Campo | Tipo | Qué es |
|---|---|---|---|
| 0 | comprobación | `u32` | |
| 4 | tipo | `u8` | 3 = desbordamiento |
| 5 | | 3 bytes | Reservado |
| 8 | siguiente | `u64` | Página siguiente del mismo valor |
| 16 | datos | | Hasta la transacción, al final de la página |

## El catálogo

Es el árbol al que apunta la página meta. La clave es el nombre de la tabla y el valor es su
definición, en JSON. La del ejemplo, con saltos de línea para que se lea bien, es:

```json
{
  "Name": "clients", "Version": 1,
  "Fields": [
    {"Name": "id", "Kind": 1, "Serial": true, "Added": 1},
    {"Name": "name", "Kind": 4, "Added": 1},
    {"Name": "city", "Kind": 4, "Nullable": true, "Added": 1}
  ],
  "Key": [{"Field": 0}],
  "Root": 5,
  "Indexes": [{"Name": "name", "Parts": [{"Field": 1, "Text": true}], "Root": 6}],
  "Serial": 2
}
```

| Campo | Qué es |
|---|---|
| `Version` | Sube en 1 cada vez que se añade o se quita un campo |
| `Kind` | 1 = int64, 2 = uint64, 3 = float64, 4 = string, 5 = bytes, 6 = bool |
| `Added`, `Dropped` | Desde qué versión existe el campo, y desde cuál ya no |
| `Default` | Valor para los registros de antes del campo, escrito como un registro |
| `Ref`, `Cascade` | La tabla a la que se refiere, y si se borra con ella |
| `Time` | Si un int64 es una fecha. Solo informa: los valores no cambian |
| `Key`, `Parts` | Posiciones dentro de `Fields`, con `Desc` y `Text` si los tienen |
| `Root` | Primera página del árbol; 0 si está vacío |
| `Unique` | Si el índice no admite repetidos |
| `Serial` | El último número asignado |

Las opciones que no están puestas no se escriben. Los campos quitados no se
borran nunca de la lista. Así los registros antiguos todavía se pueden leer, y añadir un campo no
reescribe ninguno.

## Registros

El valor en el árbol de una tabla es el registro entero, también con los campos de la clave primaria:

| Parte | Tamaño | Qué es |
|---|---|---|
| versión | 2 bytes | La `Version` de la tabla cuando se escribió |
| nulos | 1 bit por campo | 1 si es NULL. Se redondea a bytes enteros; el campo 0 es el bit más bajo |
| fijos | 8 bytes o 1 | Los campos int64, uint64, float64 (8 bytes) y bool (1), en orden |
| finales | 4 bytes cada uno | Dónde acaba cada campo string o bytes, contado desde el inicio de los datos |
| datos | | Los textos y los bytes, uno detrás de otro |

Se leen los campos que había en aquella versión, en el orden de `Fields`. Un NULL también ocupa su
lugar, para que se pueda calcular la posición de cada campo sin leer los demás.

`Store` tiene algunos tipos propios: un `time.Time` es un int64 con los microsegundos desde 1970, y un
campo `json` es un string.

## Claves

Los árboles ordenan las claves comparando sus bytes, sin saber qué son. Por eso cada tipo se escribe de
modo que el orden de los bytes sea el de los valores:

| Tipo | Cómo se escribe |
|---|---|
| uint64 | 8 bytes, big-endian |
| int64 | Igual, con el bit de signo invertido: así los negativos van primero |
| float64 | Sus bits IEEE, big-endian: si es negativo, todos invertidos; si no, solo el signo |
| bool | Un byte: 0 o 1 |
| string, bytes | Los bytes tal como son, y 0 1 al final. Un 0 de dentro se escribe 0 255 |

- **Con varios campos**, se ponen uno detrás de otro.
- **Con `desc`**, se invierten todos los bytes del campo.
- **Si puede ser NULL**, hay un byte antes: 0 para NULL, que no tiene nada más, y 1 para los
  demás.
- **Con `text`**, el texto se pasa a minúsculas y sin acentos antes de escribirlo.

En el árbol de una tabla, la clave es la clave primaria y el valor es el registro. En el de un índice,
la clave son los campos del índice seguidos de la clave primaria, y no hay ningún valor: para leer el
registro, hay que buscarlo en la tabla. Así dos registros de la misma ciudad tienen entradas
diferentes.

## Un fichero de verdad

Este programa crea un fichero con dos clientes y escribe algunos trozos:

```go
package main

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

type Client struct {
	ID   int64   `goisam:"id,key,serial"`
	Name string  `goisam:"name,index:text"`
	City *string `goisam:"city"`
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "format")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "data.db")
	db, err := goisam.Open(path, nil)
	if err != nil {
		return err
	}
	clients, err := goisam.OpenStore[Client](db, "clients")
	if err != nil {
		return err
	}
	vic := "Vic"
	if err := clients.Insert(&Client{Name: "Àngels", City: &vic}, &Client{Name: "Biel"}); err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		return err
	}

	file, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	page := func(n int) []byte { return file[n*4096 : (n+1)*4096] }
	cell := func(page []byte, i int) []byte { // la celda i de una página: su posición dice dónde está
		at := binary.LittleEndian.Uint16(page[16+2*i:])
		key := binary.LittleEndian.Uint16(page[at:])
		value := binary.LittleEndian.Uint16(page[at+2:])
		return page[at : at+4+key+value]
	}
	fmt.Printf("meta\n%s", hex.Dump(page(0)[:144]))
	fmt.Printf("table, header and slots\n%s", hex.Dump(page(5)[:20]))
	fmt.Printf("table, record 2\n%s", hex.Dump(cell(page(5), 1)))
	fmt.Printf("index, first entry\n%s", hex.Dump(cell(page(6), 0)))
	return nil
}
```

```text
meta
00000000  47 4f 49 53 41 4d 00 01  04 00 00 00 00 10 00 00  |GOISAM..........|
00000010  02 00 00 00 00 00 00 00  07 00 00 00 00 00 00 00  |................|
00000020  04 00 00 00 00 00 00 00  09 00 00 00 00 00 00 00  |................|
00000030  02 00 00 00 00 00 00 00  01 00 00 00 00 00 00 00  |................|
00000040  01 00 00 00 00 00 00 00  a7 b9 4a 18 00 00 00 00  |..........J.....|
00000050  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
00000060  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
00000070  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
00000080  00 00 00 00 00 00 00 00  00 00 00 00 67 eb c8 03  |............g...|
table, header and slots
00000000  7b 98 cd 14 01 00 02 00  ac 0f 00 00 4c 00 00 00  |{...........L...|
00000010  cf 0f ac 0f                                       |....|
table, record 2
00000000  08 00 17 00 80 00 00 00  00 00 00 02 01 00 04 02  |................|
00000010  00 00 00 00 00 00 00 04  00 00 00 04 00 00 00 42  |...............B|
00000020  69 65 6c                                          |iel|
index, first entry
00000000  10 00 00 00 61 6e 67 65  6c 73 00 01 80 00 00 00  |....angels......|
00000010  00 00 00 01                                       |....|
```

En la **página meta** se pueden leer la marca, la versión 4, páginas de 4096 bytes (`00 10 00 00`), la
transacción 2, la raíz del catálogo en la página 7, la lista de libres en la 4, y 9 páginas en total.
Han hecho falta dos transacciones: crear la tabla e insertar. Después de la primera comprobación,
las funciones son todas cero, y los últimos 4 bytes son su comprobación.

La **página 5** es una hoja (`01`) con dos celdas, que empiezan en `0fac`. Las posiciones dicen que la
primera, Àngels, está en `0fcf`, y la segunda, Biel, en `0fac`.

La celda del **registro 2** tiene una clave de 8 bytes y un valor de 23. Son:

| Bytes | Qué son |
|---|---|
| `80 00 00 00 00 00 00 02` | La clave: 2, con el bit de signo invertido |
| `01 00` | Versión 1 de la tabla |
| `04` | NULL en el campo 2, la ciudad |
| `02 00 00 00 00 00 00 00` | El ID |
| `04 00 00 00` y `04 00 00 00` | El nombre acaba en 4, y la ciudad, que está vacía, también |
| `42 69 65 6c` | `Biel` |

La **entrada del índice** tiene una clave de 16 bytes y ningún valor: `angels`, simplificado porque el
índice es `text`, con 0 1 al final, y la clave primaria, 1.

## Modo compartido

Con `Options.Shared` hay otro fichero, con `-readers` al final del nombre. No tiene ningún dato, solo
quién está leyendo:

| Byte | Campo | Tipo | Qué es |
|---|---|---|---|
| 0 | marca | 8 bytes | `GOISAMR` y 1 |
| 8 | puestos | `u64` cada uno | Uno para cada proceso: su transacción más antigua más 1, o 0 si no lee |

Cada proceso tiene bloqueado su puesto. Si muere, el sistema libera el bloqueo, y los demás saben que ya
no cuenta.

## Qué se puede esperar del formato

- **Puede cambiar hasta la versión 1.0**, pero después no: mira [más abajo](#versiones-del-formato).
- **Es igual en todos los sistemas**: se puede copiar un fichero de Linux a Windows, o de una máquina de
  64 bits a una de 32.
- **No está cifrado.** Como se ve en el ejemplo, los textos se pueden leer tal como son.
- **Lo que se borra no se limpia.** Puede quedar en el fichero hasta que se vuelva a usar ese espacio.
  Una copia hecha con `goisam compact` no tiene los registros borrados.
- **No escribas en el fichero con otro programa.** Para leerlo, tiene que estar cerrado, o tiene que ser
  una copia hecha con `goisam compact`. Una copia de seguridad es este mismo fichero comprimido con gzip.

### Versiones del formato

El número de las páginas meta es la versión del formato, y no tiene nada que ver con la de goisam:
de la 0.9.0 a la 0.13 escriben la versión 3, y la 0.14 la versión 4. `goisam check` la muestra, y
`db.Stats().Format` la da.

- **A partir de goisam 1.0, cualquier 1.x abrirá los ficheros de la 1.0 y de las 1.x anteriores.**
  Un goisam más antiguo quizá no podrá abrir los de uno más nuevo.
- **Abrir un fichero nunca lo convierte** a otra versión, y así los programas que ya lo usaban
  pueden seguir haciéndolo.
- Si goisam no conoce la versión de un fichero, `Open` da `ErrVersion` y no lo toca. Si el número
  es más alto que el suyo, hay que actualizar goisam.
- Un fichero de la versión anterior, la 3, se convierte en un fichero nuevo con
  [`Upgrade`](12-reference.md#upgrade) o `goisam upgrade`. `Restore` y `goisam recover` también
  aceptan copias y ficheros de la versión 3, y los hacen de la versión 4.

```
goisam upgrade old.db new.db
```

De versiones más antiguas, los datos se sacan con la herramienta del goisam antiguo, y se meten con
la nueva:

```
old-goisam dump data.db > data.json
goisam load new.db data.json
```

### Funciones

Lo que un goisam añade al formato a partir de la versión 4 va, cuando se puede, en un bit de las
funciones de la página meta, y no en una versión nueva. Un goisam más antiguo que encuentra un bit
que no conoce:

- en **incompat**, rechaza el fichero con `ErrVersion`;
- en **ro-compat**, solo lo abre con `ReadOnly`, y si no, da `ErrVersion`;
- en **compat**, no le hace caso, y lo conserva cuando escribe.

Así una novedad que solo usan algunos ficheros no hace ilegibles los demás para los goisam más
antiguos. De momento no hay ninguna: todos los bits son cero.

Siguiente: [Referencia](12-reference.md).
