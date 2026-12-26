# 4. Consultas

[English](../en/04-queries.md) · [Català](../ca/04-queries.md) · **Español**

Una consulta se construye encadenando métodos, y no lee nada hasta que se
pide el resultado:

```go
young, err := clients.
	By("city").Eq("Girona").
	Where(func(c *Client) bool { return c.Age < 30 }).
	OrderBy(goisam.Asc(func(c *Client) string { return c.Name })).
	Limit(10).
	Slice()
```

Se aplica siempre en este orden, la escribas como la escribas: límites del índice,
`Where`, `OrderBy` y, al final, `Limit`.

## Obtener el resultado

| Método | Devuelve |
|---|---|
| `All()` | Un iterador, para un `for` |
| `Slice()` | Una lista |
| `First()` | El primer registro, o `ErrNotFound` |
| `Count()` | Cuántos hay |
| `Keys()` | Los valores del índice y la clave primaria, sin leer los registros |

`All` lee los registros a medida que los pides, y no los tiene todos en memoria.
En cada vuelta da un registro y un error:

```go
for c, err := range clients.All() {
	if err != nil {
		return err
	}
	fmt.Println(c.ID, c.Name)
}
```

`clients.All()` es lo mismo que `clients.By("").All()`.

## Por índice

`By("nombre del índice")` recorre la tabla en el orden de aquel índice, y `By("")` en el
de la clave primaria. Con estos métodos se acota:

| Método | Elige |
|---|---|
| `Eq(v)` | Los que valen `v` |
| `Prefix(v)` | Los textos que empiezan por `v` |
| `From(v)`, `To(v)` | Desde `v` y hasta `v`, incluidos |
| `After(v)`, `Before(v)` | Después de `v` y antes de `v`, excluidos |
| `AfterRecord(&r)` | Los que van después de un registro. Sirve para la [paginación](09-recipes.md#paginación) |

Esto es muy rápido, por grande que sea la tabla, porque solo se lee lo
que hace falta:

```go
// Los clientes dados de alta en 2026.
start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
end := start.AddDate(1, 0, 0)
joined, err := clients.Where(func(c *Client) bool {
	return !c.Since.Before(start) && c.Since.Before(end)
}).Slice() // así se leen todos

// Lo mismo con el índice "since". Como es desc, From es la fecha más nueva.
joined, err = clients.By("since").After(end).To(start).Slice()
```

Cuidado con los índices `:desc`: los límites siguen el orden del índice, y por tanto
`From` es el valor mayor y `To` el menor. En el ejemplo, `After(end)` quiere
decir «después, en el orden del índice», o sea fechas anteriores a `end`.

### Índices de varios campos

Se pueden dar todos los valores o solo los primeros:

```go
ix := clients.By("city_name")
all, err := ix.Eq("Girona").Slice()                           // ordenados por nombre
annas, err := ix.Eq("Girona", "Anna").Slice()                 // solo las Annas
some, err := ix.From("Girona", "A").To("Girona", "M").Slice() // de la A a la M
bs, err := ix.Prefix("Girona", "B").Slice()                   // empiezan por B
```

### Buscar `nil`

```go
withoutTaxID, err := clients.By("taxid").Eq(nil).Slice()
withTaxID, err := clients.By("taxid").After(nil).Slice() // los nil van los primeros
```

### Los tipos de los valores

Los enteros se pueden dar de cualquier tipo entero: `Eq(7)` funciona con un campo
`int64` o `uint`. Los demás tipos tienen que coincidir con el del campo; si no, da
`ErrKeyType`. Un índice que no existe da `ErrNoIndex`: con
[un campo para cada índice](05-transactions.md#un-campo-para-cada-índice) lo sabrás al arrancar el programa.

## Filtrar

`Where` acepta cualquier condición, sobre cualquier campo:

```go
q := clients.Where(func(c *Client) bool {
	return c.Age >= 18 && strings.Contains(c.Name, "Anna")
})
```

Lee todos los registros que el índice no haya descartado. En una tabla de 200.000
registros son unos 50 ms; si tiene muchos más, o se hace muy a menudo, acota antes con
un índice:

```go
q := clients.By("city").Eq("Girona").Where(func(c *Client) bool { return c.Age >= 18 })
```

Si encadenas más de uno, se tienen que cumplir todos. La función no debe modificar el
registro.

## Ordenar

Si hay un índice con el orden que quieres, `By` es la mejor opción: los registros ya
están ordenados en él. Para cualquier otro orden está `OrderBy`:

```go
q := clients.OrderBy(
	goisam.Desc(func(c *Client) int { return c.Age }),
	goisam.Asc(func(c *Client) string { return c.Name }),
)
```

Cada criterio deshace los empates del anterior. `Asc` y `Desc` sirven para números
y textos. Para lo demás, escribe la comparación:

```go
q := clients.OrderBy(func(a, b *Client) int { return a.Since.Compare(b.Since) })
```

Los textos se ordenan byte a byte: las mayúsculas van antes que las minúsculas, y
las letras con acento al final. Para ordenarlos como en un listado, usa
`goisam.Fold`, que los pasa a minúsculas y les quita los acentos, o un
[índice de texto](02-structs.md#índices-de-texto):

```go
q := clients.OrderBy(goisam.Asc(func(c *Client) string { return goisam.Fold(c.Name) }))
```

`OrderBy` tiene que leerlo y guardarlo todo en memoria antes de dar el primer
registro. Con `Limit` guarda muchos menos.

`Reverse()` da la vuelta al resultado, sea el orden de un índice o de `OrderBy`:

```go
last, err := clients.By("").Reverse().Limit(5).Slice() // los cinco últimos
```

## Sumar y agrupar

`goisam.Sum` suma un valor de cada registro de la consulta:

```go
total, err := goisam.Sum(invoices.By("client").Eq(7),
	func(i *Invoice) int64 { return i.Total })
```

`goisam.GroupBy` lo hace por grupos. Le tienes que decir qué tienen en común los registros
de un grupo y qué valor se tiene que sumar:

```go
perClient, err := goisam.GroupBy(invoices.By("client"),
	func(i *Invoice) int64 { return i.ClientID },
	func(i *Invoice) int64 { return i.Total })
for _, g := range perClient {
	fmt.Println(g.Key, g.Count, g.Sum, g.Min, g.Max, g.Mean())
}
```

Para contar, `goisam.CountBy`:

```go
perCity, err := goisam.CountBy(clients.By(""), func(c *Client) string { return c.City })
for _, g := range perCity {
	fmt.Println(g.Key, g.Count)
}
```

Y `goisam.Summarize` es como `Sum`, pero da también `Count`, `Min`, `Max` y `Mean()`.

- Sirven con cualquier consulta, también con `Where`, `Limit` o dentro de una
  transacción. Para toda la tabla, `By("")`.
- Los grupos salen en el orden en que la consulta los encuentra: con `By("client")`, por
  cliente. Para otro orden, como de más a menos, usa `slices.SortFunc`.
- Para agrupar por meses, la clave puede ser `i.Date.Format("2006-01")`. Por más de una cosa
  a la vez, una estructura.
- La clave no puede ser un puntero: devuelve el valor, y decide qué haces con los `nil`.
- Tienen que leer todos los registros de la consulta, pero en memoria solo tienen un
  resumen por grupo. Contarlos todos es más rápido con `Count()`.
- Si la suma no cabe en el tipo, da `ErrSumOverflow`. Con dinero, suma céntimos en un
  `int64`: los `float64` no suman exactamente los decimales.

## Consultas lentas

`Explain` ejecuta una consulta y dice cuántos registros ha tenido que leer para encontrar los
que devuelve:

```go
fromVic := clients.Where(func(c *Client) bool { return c.City == "Vic" })
plan, err := fromVic.Explain()
if err != nil {
	return err
}
fmt.Println(plan) // clients by primary key: 20000 read, 36 returned, 7.011ms
```

Si lee muchos más de los que devuelve, falta un índice. Aquí, uno por ciudad: con
`clients.By("city").Eq("Vic")` leería 36.

- Si dice `sorted in memory`, hay un `OrderBy`. Con un índice en ese orden, un `Limit(20)` solo
  leería 20.
- Pruébalo con tantos registros como habrá de verdad: con pocos, todo va deprisa.
- El resultado es un `goisam.Plan`, con `Read`, `Returned` y los demás campos. En un test, puedes
  comprobar que una consulta importante no lea demasiados.
- Para un `Update` o un `Delete`, llama antes a `Explain` con la misma consulta: no modifica nada.

## Modificar y borrar en bloque

Una consulta también puede modificar o borrar los registros que elige. Devuelven
cuántos han tocado:

```go
n, err := clients.By("city").Eq("Girona").Update(func(c *Client) { c.Zone = 17 })
if err != nil {
	return err
}
fmt.Println("modified:", n)

n, err = clients.Where(func(c *Client) bool { return c.Inactive }).Delete()
```

- **Se hace todo o nada.** Si hay un error a medias, no queda ningún cambio.
- La función de `Update` no puede cambiar la clave primaria: da `ErrBadRow`.
- `clients.By("").Delete()` vacía la tabla. No hay ningún aviso.
- `Delete` no cuenta los registros que caen [en cascada](06-relations.md#borrar-en-cascada).
- Un campo `unique` no se puede repetir ni un momento. Para sumar 1 a todos, empieza por el
  mayor: `By("position").Reverse().Update(...)`.
- Para vaciar una tabla grande, es mejor `clients.Clear()`: no lee los registros, y por eso
  no necesita memoria, por muchos que haya.

## Cancelar

En un servidor web, si el cliente se va, una consulta larga continúa hasta el final. Con
`WithContext` se detiene, y da `ctx.Err()` como error:

```go
list, err := clients.By("city").Eq("Vic").WithContext(ctx).Slice() // ctx es, por ejemplo, el r.Context() de una petición HTTP
```

También se mira en `Count`, `Update` y `Delete`. Dentro de una transacción con contexto (mira
[Cancelar](05-transactions.md#cancelar)), no hace falta.

## Reutilizar consultas

Cada método devuelve una consulta nueva y no toca la anterior. Se pueden guardar a
medias y completarlas según convenga:

```go
func search(clients *goisam.Store[Client], city string, onlyActive bool) ([]Client, error) {
	q := clients.By("city")
	if city != "" {
		q = q.Eq(city)
	}
	if onlyActive {
		q = q.Where(func(c *Client) bool { return !c.Inactive })
	}
	return q.Slice()
}
```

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

type Book struct {
	ID     int     `goisam:"id,key,serial"`
	Title  string  `goisam:"title"`
	Author string  `goisam:"author,index=author_year:1"`
	Year   int     `goisam:"year,index=author_year:2,index"`
	ISBN   *string `goisam:"isbn,unique"`
}

func show(what string, q goisam.Query[Book]) {
	fmt.Println(what)
	for b, err := range q.All() {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("  %d  %s (%s)\n", b.Year, b.Title, b.Author)
	}
}

func main() {
	dir, err := os.MkdirTemp("", "books")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "books.db"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	books, err := goisam.OpenStore[Book](db, "books")
	if err != nil {
		log.Fatal(err)
	}
	isbn := "978-84-297-0000-0"
	err = books.Insert(
		&Book{Title: "La plaça del Diamant", Author: "Rodoreda", Year: 1962, ISBN: &isbn},
		&Book{Title: "Bearn", Author: "Villalonga", Year: 1956},
		&Book{Title: "Mirall trencat", Author: "Rodoreda", Year: 1974},
		&Book{Title: "Incerta glòria", Author: "Sales", Year: 1956},
		&Book{Title: "Aloma", Author: "Rodoreda", Year: 1938},
	)
	if err != nil {
		log.Fatal(err)
	}

	show("By Rodoreda, by year:", books.By("author_year").Eq("Rodoreda"))
	show("By Rodoreda, since 1960:", books.By("author_year").From("Rodoreda", 1960).To("Rodoreda"))
	show("Between 1950 and 1969:", books.By("year").From(1950).To(1969))
	show("The newest:", books.By("year").Reverse().Limit(1))
	show("With an ISBN:", books.By("isbn").After(nil))
	show("Short titles, alphabetically:", books.
		Where(func(b *Book) bool { return len(b.Title) < 15 }).
		OrderBy(goisam.Asc(func(b *Book) string { return b.Title })))
}
```

Escribe:

```text
By Rodoreda, by year:
  1938  Aloma (Rodoreda)
  1962  La plaça del Diamant (Rodoreda)
  1974  Mirall trencat (Rodoreda)
By Rodoreda, since 1960:
  1962  La plaça del Diamant (Rodoreda)
  1974  Mirall trencat (Rodoreda)
Between 1950 and 1969:
  1956  Bearn (Villalonga)
  1956  Incerta glòria (Sales)
  1962  La plaça del Diamant (Rodoreda)
The newest:
  1974  Mirall trencat (Rodoreda)
With an ISBN:
  1962  La plaça del Diamant (Rodoreda)
Short titles, alphabetically:
  1938  Aloma (Rodoreda)
  1956  Bearn (Villalonga)
  1974  Mirall trencat (Rodoreda)
```

Siguiente: [Transacciones](05-transactions.md).
