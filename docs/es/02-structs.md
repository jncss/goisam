# 2. Estructuras y tags

[English](../en/02-structs.md) · [Català](../ca/02-structs.md) · **Español**

Cada campo exportado de la estructura es un campo de la tabla. El tag dice cómo se llama
y qué tiene de especial:

```go
type Client struct {
	ID       int64     `goisam:"id,key,serial"`
	Name     string    `goisam:"name,index=city_name:2"`
	City     string    `goisam:"city,index,index=city_name:1"`
	TaxID    *string   `goisam:"taxid,unique"`
	Age      int       `goisam:"age"`
	Since    time.Time `goisam:"since,index:desc"`
	Zone     int       `goisam:"zone"`
	Inactive bool      `goisam:"inactive"`
	Notes    string    `goisam:"-"` // no se guarda
}
```

El formato es `goisam:"nombre,opción,opción"`. Si no hay nombre se usa el de Go, y
un campo sin tag también se guarda. Una opción mal escrita da un error al abrir la
tabla, así que las erratas se ven enseguida.

> Pon siempre el nombre en el tag. Así podrás cambiar el nombre del campo en Go sin tocar
> los datos.

## Opciones

| Opción | Qué hace |
|---|---|
| `key` | Forma parte de la clave primaria. Como mínimo tiene que haber uno. |
| `serial` | Si vale 0 al insertar, toma el número siguiente. |
| `index` | Tiene un índice que se llama como el campo. |
| `index=nombre` | Forma parte del índice `nombre`. |
| `unique`, `unique=nombre` | Como `index`, pero sin valores repetidos. |
| `index:text`, `unique:text` | El índice no distingue mayúsculas ni acentos. |
| `was=nombreviejo` | El nombre que tenía antes el campo. Véase [Cambiar el nombre de un campo](#cambiar-el-nombre-de-un-campo). |
| `json` | Se guarda como JSON, sea del tipo que sea. |
| `ref=tabla` | Tiene que ser la clave de un registro de esa tabla. Véase [Relacionar tablas](06-relations.md#referencias). |
| `ref=tabla:cascade` | Además, si se borra aquel registro también se borra este. |

## Clave primaria

Identifica cada registro y no se puede repetir. Puede ser de cualquier tipo simple:

```go
type Product struct {
	Code string `goisam:"code,key"`
	Name string `goisam:"name"`
}
```

Puede tener varios campos. El número dice en qué orden van:

```go
type Line struct {
	InvoiceID int64 `goisam:"invoice,key:1"`
	Num       int   `goisam:"num,key:2"`
	Amount    int64 `goisam:"amount"`
}
```

Los registros se guardan ordenados por la clave primaria. En este caso, todas las
líneas de una factura están juntas en el disco y leerlas es muy rápido.

Una vez creada la tabla, la clave primaria no se puede cambiar.

### Numeración automática

Con `serial`, un campo `int` o `int64` que valga 0 toma el número siguiente, e
`Insert` lo escribe en la estructura. El primero es el 1. Los números de los registros
borrados no se vuelven a usar. Si pones tú un número, se respeta,
y la numeración continúa a partir del más grande.

Puede haber uno por tabla, y no hace falta que sea la clave.

## Índices

Sin índice, encontrar un registro por un campo obliga a mirarlos todos. Con índice, va
directamente. A cambio, cada índice ocupa espacio y hace un poco más lento escribir.

Un índice de **varios campos** sirve para buscar por el primero, o por el primero y el
segundo, pero no solo por el segundo. El índice `city_name` de más arriba da los
clientes de una ciudad ordenados por nombre:

```go
fromGirona, err := clients.By("city_name").Eq("Girona").Slice()
```

Con `:desc`, el orden es de mayor a menor. Se puede combinar con la posición:
`index=date_amount:2:desc`.

Un índice `unique` impide repetidos: insertar uno da `ErrDuplicate`. Los `nil`
no cuentan como repetidos, y puede haber muchos clientes sin NIF.

### Índices de texto

Un índice normal compara los textos byte a byte: «Zoe» va antes que «anna», y «Àngels»,
después de ambas. Con `:text` no se distinguen mayúsculas ni acentos, ni al
ordenar ni al buscar:

```go
type Person struct {
	ID    int64  `goisam:"id,key,serial"`
	Name  string `goisam:"name,index:text"`
	Email string `goisam:"email,unique:text"`
}

people, err := goisam.OpenStore[Person](db, "people")
if err != nil {
	return err
}
found, err := people.By("name").Eq("angels").Slice() // también «Àngels» y «ÀNGELS»
```

- El registro conserva el texto tal como lo has escrito. Solo cambia el índice.
- Con `unique:text`, `Anna@example.com` y `anna@example.com` son repetidos.
- Se combina con el resto: `index=city_name:2:text`, `index:desc:text`.
- `ç` es como `c`, `ñ` como `n`, y el punto volado del catalán `l·l` no cuenta. Funciona
  con los alfabetos latino, griego y cirílico.
- Solo sirve para campos `string`, y no en la clave primaria.

`goisam.Fold(text)` hace la misma simplificación, por si la quieres en un `Where` o un
`OrderBy`.

## Tipos

| Tipo de Go | Comentarios |
|---|---|
| `int`, `int8`... `int64`, `uint`... `uint64` | |
| `float32`, `float64` | Para dinero, usa enteros (céntimos) |
| `string`, `bool`, `[]byte` | Un `[]byte` nil se lee como vacío |
| `time.Time` | Precisión de microsegundos; siempre se lee en UTC |
| Tipos definidos a partir de estos | `type State string`, `time.Duration`... |
| Un puntero a cualquiera de ellos | Admite `nil` |
| Cualquier otro, con `json` | Listas, mapas, estructuras... |

### Valores que pueden faltar

Un campo normal siempre tiene un valor: si no pones nada, `0` o `""`. Para distinguir
«no lo sé» de «cero», usa un puntero:

```go
taxID := "12345678Z"
err := clients.Insert(
	&Client{Name: "Anna", TaxID: &taxID},
	&Client{Name: "Biel"}, // TaxID es nil
)
```

Los `nil` se ordenan antes que cualquier otro valor. La clave primaria no puede tener
ninguno.

### Listas y estructuras

Con `json` se puede guardar cualquier cosa, pero no se le puede poner ningún índice:

```go
type Address struct {
	Street  string
	ZipCode string
}

type Contact struct {
	ID      int64    `goisam:"id,key,serial"`
	Phones  []string `goisam:"phones,json"`
	Address Address  `goisam:"address,json"`
}
```

Si tienes que buscar dentro de una lista, es mejor hacer con ella una
[tabla aparte](06-relations.md).

### Campos comunes

Los campos de una estructura incrustada cuentan como si fueran propios:

```go
type Audit struct {
	Created  time.Time `goisam:"created"`
	Modified time.Time `goisam:"modified"`
}

type Article struct {
	ID    int64  `goisam:"id,key,serial"`
	Title string `goisam:"title"`
	Audit
}
```

## Cambiar la estructura más adelante

No hace falta ninguna migración: `OpenStore` compara la estructura con la tabla y la
adapta, en una sola transacción. Si algo falla, la tabla queda como estaba.

| Cambio | Qué pasa |
|---|---|
| Añadir un campo | Los registros que ya existen tienen en él el valor cero, o `nil` si es un puntero |
| Añadir, cambiar o quitar un índice | Se crea, se rehace o se borra |
| Hacer `unique` un campo con repetidos | `ErrDuplicate`: primero hay que arreglar los datos |
| Añadir, cambiar o quitar un `ref` | Se comprueba que todos los registros lo cumplan; si no, `ErrNoRef` |
| Quitar un campo | Los datos **se conservan** en la tabla, y vuelven si lo pones otra vez. Si era `unique` o `ref`, [hazlo en dos pasos](#quitar-un-campo-unique-o-ref) |
| Cambiar el nombre en el tag | Con [`was`](#cambiar-el-nombre-de-un-campo), los datos se conservan. Sin él, es como quitar uno y añadir otro: el nuevo sale vacío |
| Cambiar el tamaño de un número (`int64` a `int8`) | La tabla se abre y no cambia nada en ella. [Los valores no se comprueban](#cambiar-el-tamaño-de-un-número) |
| Cambiar el tipo, si es puntero, la clave primaria o `serial` | `ErrSchema` |

Como los campos que faltan se conservan, un programa antiguo y uno nuevo pueden
trabajar con el mismo fichero sin perderse datos el uno al otro. Pero cada uno,
al abrir la tabla, pone sus índices y sus referencias.

### Cambiar el nombre de un campo

Si solo cambias el nombre en Go, no hay que hacer nada: el que cuenta es el del tag. Para
cambiar el del tag, escribe en él el antiguo con `was`:

```go
type Contact struct {
	ID    int64  `goisam:"id,key,serial"`
	Email string `goisam:"email,index,was=mail"` // antes era "mail"
}
```

Al abrir la tabla, el campo cambia de nombre y conserva los datos. Es instantáneo, por grande
que sea la tabla, y también sirve para la clave primaria y para los campos con `serial`,
`index` o `ref`.

- **El `was` se puede quedar ahí para siempre.** Si la tabla ya tiene el nombre nuevo, no hace
  nada. Así todavía se puede abrir una copia de seguridad o un fichero de hace tiempo.
- Si ha tenido más de un nombre, ponlos todos: `was=mail,was=address`.
- **Si ya has abierto la tabla sin el `was`**, hay dos campos, y el nuevo está vacío. El `was` ya
  no ayuda: copia los valores como en el apartado siguiente.
- Actualiza a la vez todos los programas que usen el fichero. Uno antiguo no encontraría el
  campo, o lo volvería a crear, vacío.

### Cambiar el nombre de una tabla

Con [`OpenAll`](05-transactions.md#sin-with-openall), escribe el nombre antiguo con `was` en el
tag de la tabla:

```go
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients,was=customers"` // antes era "customers"
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`
}
```

Al abrirla, la tabla cambia de nombre y conserva los registros y los índices. Es instantáneo, y
los `ref` de las otras tablas que se refieren a ella también cambian.

- **Actualiza el `ref` de las otras estructuras** con el nombre nuevo: `ref=clients`.
- Como con los campos, **el `was` se puede quedar ahí para siempre**, y se puede repetir.
- Con `OpenStore` no hay `was`: cámbiale el nombre antes de abrirla, con `tx.RenameTable` o
  con [`goisam rename`](07-file.md#la-herramienta-goisam):

```go
err := db.Update(func(tx *goisam.Tx) error {
	return tx.RenameTable("customers", "clients")
})
```

### Quitar un campo unique o ref

Como la tabla conserva el campo, también conserva sus condiciones: los registros nuevos
tendrían todos en él el mismo valor vacío, y el segundo daría `ErrDuplicate`; o `ErrNoRef`, con un
`ref`. Primero quita solo la opción y abre la tabla una vez. Después ya puedes quitar el campo.

Si ya lo has quitado, ponlo otra vez sin la opción, abre la tabla y vuelve a quitarlo. Con un
puntero no hay ningún problema: el valor es `nil`.

### Cambiar el tamaño de un número

La tabla solo guarda si un número es entero, entero sin signo o con decimales, no su tamaño. Por
eso puedes cambiar un `int8` por un `int64` sin hacer nada más. Al revés también, pero `OpenStore`
no lee todos los registros para ver si caben: es al leer uno que no cabe cuando sale `ErrSchema`.
El registro no se pierde: vuelve al tipo más grande y se podrá leer otra vez. Un `float32`,
además, redondea los valores que lee.

Un `time.Time` se guarda como un entero, los microsegundos desde 1970. Si cambias un `int64` que
tenía segundos por un `time.Time`, no hay ningún error, pero las fechas salen mal: pasa los datos
a un campo nuevo.

El fichero también apunta qué campos son fechas, para que la
[herramienta](07-file.md#la-herramienta-goisam) y otros programas las muestren como tales.
`OpenStore` lo hace solo, también en los ficheros que ya existían.

### Pasar datos a un campo nuevo

Para cambiar el tipo de un campo, añade uno nuevo, copia en él los valores una vez y
deja de usar el antiguo:

```go
type Product struct {
	Code  string  `goisam:"code,key"`
	Price float64 `goisam:"price"` // el antiguo, en euros
	Cents int64   `goisam:"cents"` // el nuevo
}

products, err := goisam.OpenStore[Product](db, "products")
if err != nil {
	return err
}
_, err = products.Where(func(p *Product) bool { return p.Cents == 0 }).
	Update(func(p *Product) { p.Cents = int64(math.Round(p.Price * 100)) })
```

Siguiente: [Guardar y leer registros](03-records.md).
