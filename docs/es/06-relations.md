# 6. Relacionar tablas

[English](../en/06-relations.md) · [Català](../ca/06-relations.md) · **Español**

Una relación es un campo con la clave de la otra tabla, y un índice para encontrarlos. Para
leer dos tablas juntas están [`Join` y `JoinMany`](#leer-dos-tablas-juntas). Para lo
demás, haz un bucle: como todo pasa dentro del mismo proceso, una búsqueda por cada
registro cuesta microsegundos como mucho.

| Relación | Cómo se hace |
|---|---|
| Un cliente tiene muchas facturas | `Invoice.ClientID` con `index` y `ref=clients` |
| Una factura tiene muchas líneas | `Line` con clave `(InvoiceID, Num)` y `ref=invoices:cascade`: no hace falta índice |
| Muchos con muchos | Una tabla aparte con los dos identificadores en la clave |

## Referencias

Con `ref=tabla`, goisam comprueba que el otro registro exista:

```go
type Order struct {
	ID       int64  `goisam:"id,key,serial"`
	ClientID int64  `goisam:"client,index,ref=clients"`
	Agent    *int64 `goisam:"agent,index,ref=clients"` // puede ser nil
}

orders, err := goisam.OpenStore[Order](db, "orders")
if err != nil {
	return err
}
err = orders.Insert(&Order{ClientID: 99})
if errors.Is(err, goisam.ErrNoRef) {
	fmt.Println("there is no client 99")
}
err = clients.Delete(7)
if errors.Is(err, goisam.ErrInUse) {
	fmt.Println("client 7 has orders")
}
```

- **El campo** tiene que tener `index` o `unique`, o ser el primero de la clave primaria. Si
  no, borrar un cliente obligaría a mirar todos los pedidos.
- **La otra tabla** tiene que tener una clave primaria de un solo campo, del mismo tipo. Puede
  ser la misma tabla: `Boss *int64` con `ref=employees`.
- **Si puede faltar**, usa un puntero. El `0` no quiere decir «ninguno»: se buscaría el
  registro 0.
- **El orden cuenta.** Primero se inserta el cliente y después el pedido, y se borran
  al revés. Los que borra a la vez el `Delete` de una consulta se pueden referir los unos
  a los otros, en cualquier orden.
- **Al abrir las tablas**, `OpenStore` necesita que la otra ya exista. `OpenAll`
  acepta cualquier orden.
- **En una tabla con datos**, añadir `ref` los comprueba todos. Si alguno no lo
  cumple, da `ErrNoRef` y no cambia nada.

### Borrar en cascada

Las líneas no tienen sentido sin la factura. Con `:cascade`, al borrar la factura
se borran solas:

```go
type InvoiceLine struct {
	InvoiceID   int64  `goisam:"invoice,key:1,ref=invoices:cascade"`
	Num         int    `goisam:"num,key:2"`
	Description string `goisam:"description"`
}
```

- El tag va en la tabla que **desaparece**, y dice de quién depende.
- La cascada continúa: si otros registros dependen de las líneas, también caen.
- Es todo o nada. Si alguno de los que tienen que caer tiene una referencia sin `cascade`,
  da `ErrInUse` y no se borra nada.
- No hay ningún aviso de cuántos borra. Ponlo donde el registro es una parte del
  otro, como las líneas, y no donde es una cosa por sí misma, como las facturas
  de un cliente.
- Los registros que caen se tienen en cuenta todos a la vez antes de borrar ninguno: si
  son millones, hace falta memoria para sus claves.

## Leer dos tablas juntas

`Join` da cada registro de una consulta con aquel al que se refiere. Se le dice el nombre
del campo que tiene el `ref`:

```go
for p, err := range goisam.Join(invoices.By("date").Limit(20), "client", clients) {
	if err != nil {
		return err
	}
	fmt.Println(p.Left.ID, p.Right.Name) // p.Right es un *Client
}
```

`JoinMany` va al revés: cada registro con todos los que se refieren a él.

```go
for p, err := range goisam.JoinMany(clients.By("city").Eq("Girona"), invoices, "client") {
	if err != nil {
		return err
	}
	fmt.Println(p.Left.Name, len(p.Right)) // p.Right es un []Invoice
}
```

- **El campo debe tener `ref`** a la otra tabla. Si no, el bucle da `ErrSchema`.
- **La consulta decide** qué registros salen y en qué orden. Para filtrar por la otra
  tabla, empieza por ella: el segundo ejemplo da las facturas de los clientes de Girona.
- **En `Join`, `Right` es `nil`** solo si lo es el campo: un puntero sin valor.
- **En `JoinMany` también salen los que no tienen ninguno**, con `Right` vacío. Su orden
  es el de la clave primaria, si empieza por el campo, o si no el del primer índice de la
  estructura que empieza por él. Con `index=client_date:1` e `index=client_date:2:desc`,
  cada cliente tiene las facturas de más nueva a más antigua.
- **Todo se lee en una sola transacción**, y por tanto las dos tablas siempre
  concuerdan. Dentro de un `Update`, usa
  [`With`](05-transactions.md#usa-siempre-with) u `OpenAll`, como siempre.
- **Para ordenar por la otra tabla**, guarda las parejas en un slice y ordénalo con
  `slices`.

## Un ejemplo completo

Clientes, facturas y líneas. Crea una factura con sus líneas, la consulta y la
rehace. Las líneas caen con la factura, pero un cliente que tiene alguna no se puede borrar.

```go
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

type Client struct {
	ID   int64  `goisam:"id,key,serial"`
	Name string `goisam:"name"`
}

type Invoice struct {
	ID       int64 `goisam:"id,key,serial"`
	ClientID int64 `goisam:"client,index,ref=clients"`
	Total    int64 `goisam:"total"` // en céntimos
}

type Line struct {
	InvoiceID   int64  `goisam:"invoice,key:1,ref=invoices:cascade"`
	Num         int    `goisam:"num,key:2"`
	Description string `goisam:"description"`
	Amount      int64  `goisam:"amount"`
}

// Shop reúne las tablas, y hace pasar las reglas por un solo sitio.
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients"`
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`
	Lines    *goisam.Store[Line]    `goisam:"lines"`
}

// Bill guarda la factura y sus líneas, o nada. Si el cliente no existe, la
// referencia hace fallar el Insert.
func (s *Shop) Bill(clientID int64, lines ...Line) (Invoice, error) {
	inv := Invoice{ClientID: clientID}
	err := s.Update(func(s *Shop) error {
		for _, l := range lines {
			inv.Total += l.Amount
		}
		if err := s.Invoices.Insert(&inv); err != nil { // rellena inv.ID
			return err
		}
		for i, l := range lines {
			l.InvoiceID, l.Num = inv.ID, i+1
			if err := s.Lines.Insert(&l); err != nil {
				return err
			}
		}
		return nil
	})
	return inv, err
}

// Redo sustituye una factura por una nueva. Como Bill continúa esta
// transacción, si falla se conserva la antigua.
func (s *Shop) Redo(id int64, lines ...Line) (inv Invoice, err error) {
	err = s.Update(func(s *Shop) error {
		old, err := s.Invoices.Get(id)
		if err != nil {
			return err
		}
		if err := s.Invoices.Delete(id); err != nil { // y sus líneas
			return err
		}
		inv, err = s.Bill(old.ClientID, lines...)
		return err
	})
	return inv, err
}

// List escribe cada factura con el nombre del cliente y sus líneas.
func (s *Shop) List() error {
	return s.View(func(s *Shop) error {
		for p, err := range goisam.Join(s.Invoices.By(""), "client", s.Clients) {
			if err != nil {
				return err
			}
			inv, c := p.Left, p.Right
			fmt.Printf("Invoice %d, %s: %.2f €\n", inv.ID, c.Name, float64(inv.Total)/100)
			for l, err := range s.Lines.By("").Eq(inv.ID).All() {
				if err != nil {
					return err
				}
				fmt.Printf("  %d. %s: %.2f €\n", l.Num, l.Description, float64(l.Amount)/100)
			}
		}
		return nil
	})
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "shop")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "shop.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()
	s, err := goisam.OpenAll[Shop](db)
	if err != nil {
		return err
	}

	anna, biel := Client{Name: "Anna"}, Client{Name: "Biel"}
	if err := s.Clients.Insert(&anna, &biel); err != nil {
		return err
	}
	if _, err := s.Bill(anna.ID, Line{Description: "Chair", Amount: 4950}, Line{Description: "Table", Amount: 12000}); err != nil {
		return err
	}
	inv, err := s.Bill(biel.ID, Line{Description: "Lamp", Amount: 2500})
	if err != nil {
		return err
	}
	if err := s.List(); err != nil {
		return err
	}

	_, err = s.Bill(99, Line{Description: "Nothing", Amount: 1})
	fmt.Println("the client does not exist:", errors.Is(err, goisam.ErrNoRef))
	err = s.Clients.Delete(anna.ID)
	fmt.Println("Anna has invoices:", errors.Is(err, goisam.ErrInUse))
	fmt.Println("delete Biel's invoice:", s.Invoices.Delete(inv.ID))
	fmt.Println("delete Biel:", s.Clients.Delete(biel.ID))
	redone, err := s.Redo(1, Line{Description: "Chair", Amount: 4500})
	if err != nil {
		return err
	}
	fmt.Printf("redone invoice: %d, for %.2f €\n", redone.ID, float64(redone.Total)/100)
	n, err := s.Lines.By("").Count()
	fmt.Println("lines left:", n)
	return err
}
```

Escribe:

```text
Invoice 1, Anna: 169.50 €
  1. Chair: 49.50 €
  2. Table: 120.00 €
Invoice 2, Biel: 25.00 €
  1. Lamp: 25.00 €
the client does not exist: true
Anna has invoices: true
delete Biel's invoice: <nil>
delete Biel: <nil>
redone invoice: 3, for 45.00 €
lines left: 1
```

Lo que vale la pena copiar:

- **Una estructura con todas las tablas.** `OpenAll` las abre, y `s.Update` y `s.View`
  las dan dentro de una transacción. Véase
  [Transacciones](05-transactions.md#sin-with-openall).
- **Funciones hechas de otras funciones.** `Redo` llama a `Bill`, que también se
  puede llamar sola.
- **Las referencias en los tags.** Así no hay manera de dejar una factura sin
  cliente, ni una línea sin factura, aunque el programa se equivoque.
- **Las demás reglas, en tus funciones**, dentro de una transacción.
- **El total guardado en la factura.** Se calcula una sola vez, cuando se crea.

## Muchos con muchos

Un alumno va a muchos cursos, y un curso tiene muchos alumnos:

```go
type Enrollment struct {
	StudentID int64 `goisam:"student,key:1,ref=students:cascade"`
	CourseID  int64 `goisam:"course,key:2,index,ref=courses:cascade"`
}

enrollments, err := goisam.OpenStore[Enrollment](db, "enrollments")
if err != nil {
	return err
}
courses, err := enrollments.By("").Eq(7).Slice()        // los cursos del alumno 7
students, err := enrollments.By("course").Eq(3).Slice() // los alumnos del curso 3
```

La clave impide matricular al mismo alumno dos veces en el mismo curso. Si se borra
el alumno o el curso, la matrícula desaparece.

## Totales y agrupaciones

Para sumar o contar por grupos está [`GroupBy`](04-queries.md#sumar-y-agrupar). Para lo
demás, un bucle y un mapa:

```go
latest := map[int64]time.Time{} // la última factura de cada cliente
for inv, err := range invoices.All() {
	if err != nil {
		return err
	}
	if inv.Date.After(latest[inv.ClientID]) {
		latest[inv.ClientID] = inv.Date
	}
}
```

Si la tabla es grande y un total se consulta a menudo, guárdalo en un campo del cliente y
actualízalo en la misma transacción que la factura.

Siguiente: [El fichero](07-file.md).
