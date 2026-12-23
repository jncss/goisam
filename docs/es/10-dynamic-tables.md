# 10. Tablas sin estructuras

[English](../en/10-dynamic-tables.md) · [Català](../ca/10-dynamic-tables.md) · **Español**

Si no conoces los campos al escribir el programa (por ejemplo, en una herramienta que abre
cualquier fichero), se puede trabajar directamente con las tablas. Un registro es una
lista de valores, en el orden de los campos.

**Para un programa normal es mejor `OpenStore`.** Las tablas son las mismas: se
pueden usar las dos maneras a la vez. Pero aquí no se llama al
[`Validate`](03-records.md#validar-antes-de-guardar) de ninguna estructura.

## Un ejemplo completo

```go
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "tables")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "tables.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()

	err = db.Update(func(tx *goisam.Tx) error {
		t, err := tx.CreateTable(goisam.Def{
			Name: "readings",
			Fields: []goisam.Field{
				{Name: "id", Kind: goisam.Int64, Serial: true},
				{Name: "sensor", Kind: goisam.String},
				{Name: "degrees", Kind: goisam.Float64, Nullable: true},
			},
			Key: []goisam.KeyField{{Name: "id"}},
			Indexes: []goisam.Index{
				{Name: "sensor", Fields: []goisam.KeyField{{Name: "sensor"}, {Name: "degrees", Desc: true}}},
			},
		})
		if err != nil {
			return err
		}
		for _, row := range [][]any{
			{nil, "kitchen", 21.5}, // nil en el serial: el número siguiente
			{nil, "kitchen", 23.0},
			{nil, "balcony", 12.25},
			{nil, "kitchen", nil},
		} {
			if err := t.Insert(row...); err != nil {
				return err
			}
		}
		// Añadir un campo no reescribe ningún registro.
		return t.AddField(goisam.Field{Name: "valid", Kind: goisam.Bool, Default: true})
	})
	if err != nil {
		return err
	}

	return db.View(func(tx *goisam.Tx) error {
		names, err := tx.Tables()
		if err != nil {
			return err
		}
		for _, name := range names {
			t, err := tx.Table(name)
			if err != nil {
				return err
			}
			fmt.Println(name, t.Columns())
		}

		t, err := tx.Table("readings")
		if err != nil {
			return err
		}
		c, err := t.Cursor("sensor")
		if err != nil {
			return err
		}
		for ok := c.Seek("kitchen"); ok && c.Matches("kitchen"); ok = c.Next() {
			row, err := c.Row()
			if err != nil {
				return err
			}
			fmt.Println(row...)
		}
		return c.Err()
	})
}
```

Escribe:

```text
readings [id sensor degrees valid]
2 kitchen 23 true
1 kitchen 21.5 true
4 kitchen <nil> true
```

## Tipos

| `Kind` | Se lee como |
|---|---|
| `Int64` | `int64` |
| `Uint64` | `uint64` |
| `Float64` | `float64` |
| `String` | `string` |
| `Bytes` | `[]byte` |
| `Bool` | `bool` |

Un `NULL` se lee como `nil`. `Store` guarda `time.Time` como `Int64`, en
microsegundos desde 1970, y los campos `json` como `String`. `Field.Time` dice qué
`Int64` son fechas: el valor que se lee y se escribe sigue siendo un `int64`, pero la
herramienta lo muestra como una fecha.

## Tablas

`tx.Table(nombre)` abre una tabla y `tx.CreateTable(def)` la crea. Solo valen dentro de
la transacción. `tx.DropTable(nombre)` la borra con todos los datos,
salvo que otra le haga referencia. Desde fuera del programa, la herramienta lo hace con
[`goisam drop`](07-file.md#la-herramienta-goisam).
`tx.RenameTable(antiguo, nombre)` le cambia el nombre, y también los `ref` que apuntan a ella.
Un nombre puede tener hasta `goisam.MaxName` bytes, 64.

| Método de `Table` | |
|---|---|
| `Insert`, `Update`, `Upsert` | Reciben un valor para cada campo, en orden |
| `InsertSerial` | Como `Insert`, y devuelve el número asignado |
| `Get`, `Delete` | Reciben la clave primaria |
| `DeleteAll` | Borra varias claves a la vez, o ninguna |
| `Columns`, `Def` | Los nombres de los campos, o la definición entera |
| `AddField`, `DropField` | Añadir o quitar un campo |
| `RenameField`, `RenameIndex` | Cambiar el nombre de un campo o de un índice, sin tocar los datos |
| `AddIndex`, `DropIndex` | Crear o borrar un índice |
| `AddRef`, `DropRef` | Poner o quitar una [referencia](06-relations.md#referencias) |
| `SetTime` | Decir si un campo `Int64` es una fecha |
| `LastSerial`, `AdvanceSerial` | Consultar o hacer avanzar la numeración |

`DropField` es la única manera de borrar de verdad un campo, porque `OpenStore` no lo
hace nunca. Desplaza la posición de los campos que van detrás.

Para añadir un campo que no sea `Nullable` hay que darle un `Default`, que es lo que
tendrán los registros que ya existen.

Una referencia se puede definir con `Field.Ref` al crear la tabla, si la otra ya
existe. Si se refieren la una a la otra, crea las dos y haz `AddRef`
después. `Field.Cascade` es el `cascade` del tag.

## Cursores

`t.Cursor("índice")`, o `t.Cursor("")` para la clave primaria, recorre la tabla en
orden. Hay que posicionarlo antes de leer:

| Método | Va a |
|---|---|
| `First`, `Last` | El primero o el último |
| `Next`, `Prev` | El siguiente o el anterior |
| `Seek(v)` | El primero que coincide con `v` o va después |
| `SeekGT(v)` | El primero después de `v` |
| `SeekLE(v)` | El último que coincide con `v` o va antes |
| `SeekLT(v)` | El último antes de `v` |

Todos devuelven `false` si no hay ningún registro. Puede ser el final o un error: al
acabar el bucle, comprueba siempre `c.Err()`.

`Row` lee el registro y `Key` solo la clave del índice, que es más rápido. En un
campo del índice con `KeyField.Text`, `Key` da el texto simplificado.

`Matches(v)` dice si el registro actual tiene esos valores en los primeros campos del
índice.

Para buscar por prefijo, el último valor tiene que ser un `goisam.Prefix`:
`c.Seek(goisam.Prefix("An"))` y `c.Matches(goisam.Prefix("An"))`.

Siguiente: [Arquitectura y formato del fichero](11-file-format.md).
