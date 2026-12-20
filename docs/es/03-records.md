# 3. Guardar y leer registros

[English](../en/03-records.md) · [Català](../ca/03-records.md) · **Español**

| Método | Si ya existe | Si no existe |
|---|---|---|
| `Insert` | `ErrDuplicate` | Lo añade |
| `Update` | Lo sustituye | `ErrNotFound` |
| `Modify` | Lo cambia | `ErrNotFound` |
| `Upsert` | Lo sustituye | Lo añade |
| `Delete` | Lo borra, o `ErrInUse` si otro le hace [referencia](06-relations.md#referencias) | `ErrNotFound` |
| `Get` | Lo devuelve | `ErrNotFound` |

«Existe» quiere decir que hay un registro con la misma clave primaria.

## Insertar

```go
anna := Client{Name: "Anna", City: "Girona", Since: time.Now()}
if err := clients.Insert(&anna); err != nil {
	return err
}
fmt.Println(anna.ID) // el número asignado
```

Se le pasa la dirección para que pueda escribir en ella el número. Acepta varios
registros, y **los inserta todos o ninguno**:

```go
var recs []*Client
for _, name := range []string{"Biel", "Carla", "David"} {
	recs = append(recs, &Client{Name: name, City: "Vic"})
}
err := clients.Insert(recs...)
```

Insertarlos juntos es muchísimo más rápido que de uno en uno, porque solo se espera al
disco una vez. Véase [Velocidad](07-file.md#velocidad).

## Leer

```go
c, err := clients.Get(7)
if errors.Is(err, goisam.ErrNotFound) {
	fmt.Println("there is no client 7")
	return nil
}
if err != nil {
	return err
}
fmt.Println(c.Name)
```

Si la clave tiene varios campos, se dan todos en orden:

```go
line, err := lines.Get(invoiceID, 1)
```

Para saber solo si un registro está, sin leerlo, está `Exists`:
`ok, err := clients.Exists(7)`.

`Get` devuelve una copia: modificarla no cambia la base de datos hasta que llames a
`Update`.

## Modificar

Para cambiar algo de un registro que ya está guardado, lo mejor es `Modify`. Lo lee, se lo da
a la función y lo guarda tal como ella lo deja:

```go
err := clients.Modify(func(c *Client) { c.City = "Olot" }, 7)
```

Nadie más lo puede cambiar mientras tanto, así que no se pierde ningún cambio de otra
goroutine. La función no debe usar la base de datos. Si tiene que mirar alguna otra cosa, o
poder echarse atrás, hazlo en [una transacción](05-transactions.md).

`Update` sustituye el registro entero. Sirve para cuando ya lo tienes completo:

```go
c, err := clients.Get(7)
if err != nil {
	return err
}
c.City = "Olot"
err = clients.Update(&c)
```

Si hicieras uno nuevo con solo el ID y la ciudad, los demás campos quedarían a cero. Y si otra
goroutine modificara el mismo cliente entre el `Get` y el `Update`, se perdería su cambio.

La clave primaria no se puede modificar: `Modify` da `ErrBadRow`. Hay que borrar el registro e
insertar otro, dentro de una transacción.

## Insertar o modificar

`Upsert` va bien para cargar datos que pueden venir repetidos, como cuando se
sincroniza con otro sistema:

```go
type Product struct {
	Code string `goisam:"code,key"`
	Name string `goisam:"name"`
}

products, err := goisam.OpenStore[Product](db, "products")
if err != nil {
	return err
}
err = products.Upsert(&Product{"A1", "Chair"}, &Product{"A2", "Table"})
```

## Borrar

```go
err := clients.Delete(7)
if errors.Is(err, goisam.ErrNotFound) {
	err = nil // ya no estaba
}
```

Para modificar o borrar muchos registros a la vez, véase
[Consultas](04-queries.md#modificar-y-borrar-en-bloque).

## Repetidos

`ErrDuplicate` sale tanto si se repite la clave primaria como un campo `unique`. Para
saber cuál, pide el `goisam.ConflictError` que lleva el error:

```go
taxID := "12345678Z"
err := clients.Insert(&Client{Name: "Eva", TaxID: &taxID})
var c *goisam.ConflictError
if errors.As(err, &c) && c.Index == "taxid" {
	return fmt.Errorf("tax ID %v belongs to another client", c.Values[0])
}
```

Véase [Saber qué ha fallado](08-errors.md#saber-qué-ha-fallado).

## Validar antes de guardar

Si la estructura tiene un método `Validate() error`, goisam lo llama antes de guardar cada
registro, y no lo guarda si devuelve un error. Así la regla está en un solo sitio:

```go
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/jncss/goisam"
)

type Product struct {
	Code  string `goisam:"code,key"`
	Name  string `goisam:"name"`
	Price int64  `goisam:"price"` // en céntimos
}

var ErrPrice = errors.New("the price cannot be negative")

func (p *Product) Validate() error {
	p.Name = strings.TrimSpace(p.Name) // también puede arreglar el registro
	if p.Name == "" {
		return fmt.Errorf("product %q has no name", p.Code)
	}
	if p.Price < 0 {
		return ErrPrice
	}
	return nil
}

// El compilador comprueba que la firma sea la correcta.
var _ goisam.Validator = (*Product)(nil)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "products")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "products.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()
	products, err := goisam.OpenStore[Product](db, "products")
	if err != nil {
		return err
	}

	if err := products.Insert(&Product{"A1", "  Chair ", 4950}); err != nil {
		return err
	}
	p, err := products.Get("A1")
	if err != nil {
		return err
	}
	fmt.Printf("%q\n", p.Name)

	err = products.Insert(&Product{"A2", "", 100})
	fmt.Println(err)
	fmt.Println(errors.Is(err, goisam.ErrInvalid))

	// También en una consulta: no modifica ninguno.
	_, err = products.By("").Update(func(p *Product) { p.Price -= 5000 })
	fmt.Println(errors.Is(err, ErrPrice))
	return nil
}
```

Escribe:

```text
"Chair"
goisam: invalid record: product "A2" has no name
true
true
```

- Se llama en `Insert`, `Update`, `Modify`, `Upsert` y el `Update` de una consulta. Si se guardan
  varios registros a la vez, `Insert`, `Update` y `Upsert` los validan todos antes de
  guardar ninguno.
- No se llama al leer ni al borrar, y los registros que ya existían no se
  revisan. Tampoco con las [tablas sin estructuras](10-dynamic-tables.md) ni con
  `goisam load`.
- Al insertar, un campo `serial` todavía vale 0.
- No uses en él la base de datos. Para comprobar que otro registro existe están
  las [referencias](06-relations.md#referencias).
- Si viene de una estructura incrustada, también se llama, salvo que la tuya tenga uno
  propio: entonces lo tienes que llamar tú.

Siguiente: [Consultas](04-queries.md).
