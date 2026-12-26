# 4. Consultes

[English](../en/04-queries.md) · **Català** · [Español](../es/04-queries.md)

Una consulta es construeix encadenant mètodes, i no llegeix res fins que se'n
demana el resultat:

```go
young, err := clients.
	By("city").Eq("Girona").
	Where(func(c *Client) bool { return c.Age < 30 }).
	OrderBy(goisam.Asc(func(c *Client) string { return c.Name })).
	Limit(10).
	Slice()
```

S'aplica sempre en aquest ordre, els escriviu com els escriviu: límits de l'índex,
`Where`, `OrderBy` i, al final, `Limit`.

## Obtenir el resultat

| Mètode | Retorna |
|---|---|
| `All()` | Un iterador, per a un `for` |
| `Slice()` | Una llista |
| `First()` | El primer registre, o `ErrNotFound` |
| `Count()` | Quants n'hi ha |
| `Keys()` | Els valors de l'índex i la clau primària, sense llegir els registres |

`All` llegeix els registres a mesura que els demaneu, i no els té tots en memòria.
A cada volta dona un registre i un error:

```go
for c, err := range clients.All() {
	if err != nil {
		return err
	}
	fmt.Println(c.ID, c.Name)
}
```

`clients.All()` és el mateix que `clients.By("").All()`.

## Per índex

`By("nom de l'índex")` recorre la taula en l'ordre d'aquell índex, i `By("")` en el
de la clau primària. Amb aquests mètodes s'acota:

| Mètode | Tria |
|---|---|
| `Eq(v)` | Els que valen `v` |
| `Prefix(v)` | Els textos que comencen per `v` |
| `From(v)`, `To(v)` | Des de `v` i fins a `v`, inclosos |
| `After(v)`, `Before(v)` | Després de `v` i abans de `v`, exclosos |
| `AfterRecord(&r)` | Els que van després d'un registre. Serveix per a la [paginació](09-recipes.md#paginació) |

Això és molt ràpid, sigui com sigui de gran la taula, perquè només es llegeix el
que cal:

```go
// Els clients donats d'alta el 2026.
start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
end := start.AddDate(1, 0, 0)
joined, err := clients.Where(func(c *Client) bool {
	return !c.Since.Before(start) && c.Since.Before(end)
}).Slice() // així es llegeixen tots

// El mateix amb l'índex "since". Com que és desc, From és la data més nova.
joined, err = clients.By("since").After(end).To(start).Slice()
```

Compte amb els índexs `:desc`: els límits segueixen l'ordre de l'índex, i per tant
`From` és el valor més gran i `To` el més petit. En l'exemple, `After(end)` vol
dir «després, en l'ordre de l'índex», o sigui dates anteriors a `end`.

### Índexs de diversos camps

Es poden donar tots els valors o només els primers:

```go
ix := clients.By("city_name")
all, err := ix.Eq("Girona").Slice()                           // ordenats per nom
annas, err := ix.Eq("Girona", "Anna").Slice()                 // només les Annes
some, err := ix.From("Girona", "A").To("Girona", "M").Slice() // de la A a la M
bs, err := ix.Prefix("Girona", "B").Slice()                   // comencen per B
```

### Cercar `nil`

```go
withoutTaxID, err := clients.By("taxid").Eq(nil).Slice()
withTaxID, err := clients.By("taxid").After(nil).Slice() // els nil van els primers
```

### Els tipus dels valors

Els enters es poden donar de qualsevol tipus enter: `Eq(7)` funciona amb un camp
`int64` o `uint`. La resta de tipus ha de coincidir amb el del camp; si no, dona
`ErrKeyType`. Un índex que no existeix dona `ErrNoIndex`: amb
[un camp per a cada índex](05-transactions.md#un-camp-per-a-cada-índex) ho sabreu en arrencar el programa.

## Filtrar

`Where` accepta qualsevol condició, sobre qualsevol camp:

```go
q := clients.Where(func(c *Client) bool {
	return c.Age >= 18 && strings.Contains(c.Name, "Anna")
})
```

Llegeix tots els registres que l'índex no hagi descartat. En una taula de 200.000
registres són uns 50 ms; si en té molts més, o es fa molt sovint, acoteu abans amb
un índex:

```go
q := clients.By("city").Eq("Girona").Where(func(c *Client) bool { return c.Age >= 18 })
```

Si n'encadeneu més d'un, s'han de complir tots. La funció no ha de modificar el
registre.

## Ordenar

Si hi ha un índex amb l'ordre que voleu, `By` és la millor opció: els registres ja
hi són ordenats. Per a qualsevol altre ordre hi ha `OrderBy`:

```go
q := clients.OrderBy(
	goisam.Desc(func(c *Client) int { return c.Age }),
	goisam.Asc(func(c *Client) string { return c.Name }),
)
```

Cada criteri desfà els empats de l'anterior. `Asc` i `Desc` serveixen per a números
i textos. Per a la resta, escriviu la comparació:

```go
q := clients.OrderBy(func(a, b *Client) int { return a.Since.Compare(b.Since) })
```

Els textos s'ordenen byte a byte: les majúscules van abans que les minúscules, i
les lletres amb accent al final. Per ordenar-los com en un llistat, feu servir
`goisam.Fold`, que els passa a minúscules i en treu els accents, o un
[índex de text](02-structs.md#índexs-de-text):

```go
q := clients.OrderBy(goisam.Asc(func(c *Client) string { return goisam.Fold(c.Name) }))
```

`OrderBy` ha de llegir-ho i guardar-ho tot en memòria abans de donar el primer
registre. Amb `Limit` en guarda molts menys.

`Reverse()` gira el resultat, sigui l'ordre d'un índex o d'`OrderBy`:

```go
last, err := clients.By("").Reverse().Limit(5).Slice() // els cinc últims
```

## Sumar i agrupar

`goisam.Sum` suma un valor de cada registre de la consulta:

```go
total, err := goisam.Sum(invoices.By("client").Eq(7),
	func(i *Invoice) int64 { return i.Total })
```

`goisam.GroupBy` ho fa per grups. Li heu de dir què tenen en comú els registres d'un
grup i quin valor s'ha de sumar:

```go
perClient, err := goisam.GroupBy(invoices.By("client"),
	func(i *Invoice) int64 { return i.ClientID },
	func(i *Invoice) int64 { return i.Total })
for _, g := range perClient {
	fmt.Println(g.Key, g.Count, g.Sum, g.Min, g.Max, g.Mean())
}
```

Per comptar, `goisam.CountBy`:

```go
perCity, err := goisam.CountBy(clients.By(""), func(c *Client) string { return c.City })
for _, g := range perCity {
	fmt.Println(g.Key, g.Count)
}
```

I `goisam.Summarize` és com `Sum`, però dona també `Count`, `Min`, `Max` i `Mean()`.

- Serveixen amb qualsevol consulta, també amb `Where`, `Limit` o dins d'una
  transacció. Per a tota la taula, `By("")`.
- Els grups surten en l'ordre en què la consulta els troba: amb `By("client")`, per
  client. Per a un altre ordre, com de més a menys, feu servir `slices.SortFunc`.
- Per agrupar per mesos, la clau pot ser `i.Date.Format("2006-01")`. Per més d'una cosa
  alhora, una estructura.
- La clau no pot ser un punter: retorneu el valor, i decidiu què feu amb els `nil`.
- Han de llegir tots els registres de la consulta, però en memòria només hi tenen un
  resum per grup. Comptar-los tots és més ràpid amb `Count()`.
- Si la suma no cap al tipus, dona `ErrSumOverflow`. Amb diners, sumeu cèntims en un
  `int64`: els `float64` no sumen exactament els decimals.

## Consultes lentes

`Explain` executa una consulta i diu quants registres ha hagut de llegir per trobar els que
retorna:

```go
fromVic := clients.Where(func(c *Client) bool { return c.City == "Vic" })
plan, err := fromVic.Explain()
if err != nil {
	return err
}
fmt.Println(plan) // clients by primary key: 20000 read, 36 returned, 7.011ms
```

Si en llegeix molts més dels que retorna, hi falta un índex. Aquí, un per ciutat: amb
`clients.By("city").Eq("Vic")` en llegiria 36.

- Si diu `sorted in memory`, hi ha un `OrderBy`. Amb un índex en aquell ordre, un `Limit(20)`
  només en llegiria 20.
- Proveu-ho amb tants registres com n'hi haurà de debò: amb pocs, tot va de pressa.
- El resultat és un `goisam.Plan`, amb `Read`, `Returned` i la resta de camps. En un test, podeu
  comprovar que una consulta important no en llegeixi massa.
- Per a un `Update` o un `Delete`, crideu abans `Explain` amb la mateixa consulta: no modifica res.

## Modificar i esborrar en bloc

Una consulta també pot modificar o esborrar els registres que tria. Retornen
quants n'han tocat:

```go
n, err := clients.By("city").Eq("Girona").Update(func(c *Client) { c.Zone = 17 })
if err != nil {
	return err
}
fmt.Println("modified:", n)

n, err = clients.Where(func(c *Client) bool { return c.Inactive }).Delete()
```

- **Es fa tot o res.** Si hi ha un error a mitges, no queda cap canvi.
- La funció d'`Update` no pot canviar la clau primària: dona `ErrBadRow`.
- `clients.By("").Delete()` buida la taula. No hi ha cap avís.
- `Delete` no compta els registres que cauen [en cascada](06-relations.md#esborrar-en-cascada).
- Un camp `unique` no es pot repetir ni un moment. Per sumar 1 a tots, comenceu pel
  més gran: `By("position").Reverse().Update(...)`.
- Per buidar una taula gran, és millor `clients.Clear()`: no llegeix els registres, i per
  això no necessita memòria, per molts que n'hi hagi.

## Cancel·lar

En un servidor web, si el client se'n va, una consulta llarga continua fins al final. Amb
`WithContext` s'atura, i dona `ctx.Err()` com a error:

```go
list, err := clients.By("city").Eq("Vic").WithContext(ctx).Slice() // ctx és, per exemple, el r.Context() d'una petició HTTP
```

També es mira a `Count`, `Update` i `Delete`. Dins d'una transacció amb context (vegeu
[Cancel·lar](05-transactions.md#cancellar)), no cal.

## Reutilitzar consultes

Cada mètode retorna una consulta nova i no toca l'anterior. Es poden guardar a
mitges i completar-les segons convingui:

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

## Un exemple complet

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

Escriu:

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

Següent: [Transaccions](05-transactions.md).
