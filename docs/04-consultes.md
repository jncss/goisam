# 4. Consultes

Una consulta es construeix encadenant mètodes, i no llegeix res fins que se'n
demana el resultat:

```go
joves, err := clients.
	By("ciutat").Eq("Girona").
	Where(func(c *Client) bool { return c.Edat < 30 }).
	OrderBy(goisam.Asc(func(c *Client) string { return c.Nom })).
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

`All` llegeix els registres a mesura que els demaneu, i no els té tots en memòria.
A cada volta dona un registre i un error:

```go
for c, err := range clients.All() {
	if err != nil {
		return err
	}
	fmt.Println(c.ID, c.Nom)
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

Això és molt ràpid, sigui com sigui de gran la taula, perquè només es llegeix el
que cal:

```go
// Els clients donats d'alta el 2026.
inici := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
final := inici.AddDate(1, 0, 0)
altes, err := clients.Where(func(c *Client) bool {
	return !c.Alta.Before(inici) && c.Alta.Before(final)
}).Slice() // així es llegeixen tots

// El mateix amb l'índex "alta". Com que és desc, From és la data més nova.
altes, err = clients.By("alta").After(final).To(inici).Slice()
```

Compte amb els índexs `:desc`: els límits segueixen l'ordre de l'índex, i per tant
`From` és el valor més gran i `To` el més petit. En l'exemple, `After(final)` vol
dir «després, en l'ordre de l'índex», o sigui dates anteriors a `final`.

### Índexs de diversos camps

Es poden donar tots els valors o només els primers:

```go
ix := clients.By("ciutat_nom")
tots, err := ix.Eq("Girona").Slice()                            // ordenats per nom
annes, err := ix.Eq("Girona", "Anna").Slice()                   // només les Annes
alguns, err := ix.From("Girona", "A").To("Girona", "M").Slice() // de la A a la M
bes, err := ix.Prefix("Girona", "B").Slice()                    // comencen per B
```

### Cercar `nil`

```go
senseNIF, err := clients.By("nif").Eq(nil).Slice()
ambNIF, err := clients.By("nif").After(nil).Slice() // els nil van els primers
```

### Els tipus dels valors

Els enters es poden donar de qualsevol tipus enter: `Eq(7)` funciona amb un camp
`int64` o `uint`. La resta de tipus ha de coincidir amb el del camp; si no, dona
`ErrKeyType`. Un índex que no existeix dona `ErrNoIndex`.

## Filtrar

`Where` accepta qualsevol condició, sobre qualsevol camp:

```go
q := clients.Where(func(c *Client) bool {
	return c.Edat >= 18 && strings.Contains(c.Nom, "Anna")
})
```

Llegeix tots els registres que l'índex no hagi descartat. En una taula de 200.000
registres són uns 50 ms; si en té molts més, o es fa molt sovint, acoteu abans amb
un índex:

```go
q := clients.By("ciutat").Eq("Girona").Where(func(c *Client) bool { return c.Edat >= 18 })
```

Si n'encadeneu més d'un, s'han de complir tots. La funció no ha de modificar el
registre.

## Ordenar

Si hi ha un índex amb l'ordre que voleu, `By` és la millor opció: els registres ja
hi són ordenats. Per a qualsevol altre ordre hi ha `OrderBy`:

```go
q := clients.OrderBy(
	goisam.Desc(func(c *Client) int { return c.Edat }),
	goisam.Asc(func(c *Client) string { return c.Nom }),
)
```

Cada criteri desfà els empats de l'anterior. `Asc` i `Desc` serveixen per a números
i textos. Per a la resta, escriviu la comparació:

```go
q := clients.OrderBy(func(a, b *Client) int { return a.Alta.Compare(b.Alta) })
```

Els textos s'ordenen byte a byte: les majúscules van abans que les minúscules, i
les lletres amb accent al final. Per ordenar-los com en un llistat, feu servir
`goisam.Fold`, que els passa a minúscules i en treu els accents, o un
[índex de text](02-estructures.md#índexs-de-text):

```go
q := clients.OrderBy(goisam.Asc(func(c *Client) string { return goisam.Fold(c.Nom) }))
```

`OrderBy` ha de llegir-ho i guardar-ho tot en memòria abans de donar el primer
registre. Amb `Limit` en guarda molts menys.

`Reverse()` gira el resultat, sigui l'ordre d'un índex o d'`OrderBy`:

```go
ultims, err := clients.By("").Reverse().Limit(5).Slice() // els cinc últims
```

## Sumar i agrupar

`goisam.Sum` suma un valor de cada registre de la consulta:

```go
total, err := goisam.Sum(factures.By("client").Eq(7),
	func(f *Factura) int64 { return f.Total })
```

`goisam.GroupBy` ho fa per grups. Li heu de dir què tenen en comú els registres d'un
grup i quin valor s'ha de sumar:

```go
perClient, err := goisam.GroupBy(factures.By("client"),
	func(f *Factura) int64 { return f.ClientID },
	func(f *Factura) int64 { return f.Total })
for _, g := range perClient {
	fmt.Println(g.Key, g.Count, g.Sum, g.Min, g.Max, g.Mean())
}
```

Per comptar, `goisam.CountBy`:

```go
perCiutat, err := goisam.CountBy(clients.By(""), func(c *Client) string { return c.Ciutat })
for _, g := range perCiutat {
	fmt.Println(g.Key, g.Count)
}
```

I `goisam.Summarize` és com `Sum`, però dona també `Count`, `Min`, `Max` i `Mean()`.

- Serveixen amb qualsevol consulta, també amb `Where`, `Limit` o dins d'una
  transacció. Per a tota la taula, `By("")`.
- Els grups surten en l'ordre en què la consulta els troba: amb `By("client")`, per
  client. Per a un altre ordre, com de més a menys, feu servir `slices.SortFunc`.
- Per agrupar per mesos, la clau pot ser `f.Data.Format("2006-01")`. Per més d'una cosa
  alhora, una estructura.
- La clau no pot ser un punter: retorneu el valor, i decidiu què feu amb els `nil`.
- Han de llegir tots els registres de la consulta, però en memòria només hi tenen un
  resum per grup. Comptar-los tots és més ràpid amb `Count()`.
- Si la suma no cap al tipus, dona `ErrSumOverflow`. Amb diners, sumeu cèntims en un
  `int64`: els `float64` no sumen exactament els decimals.

## Modificar i esborrar en bloc

Una consulta també pot modificar o esborrar els registres que tria. Retornen
quants n'han tocat:

```go
n, err := clients.By("ciutat").Eq("Girona").Update(func(c *Client) { c.Zona = 17 })
if err != nil {
	return err
}
fmt.Println("modificats:", n)

n, err = clients.Where(func(c *Client) bool { return c.Baixa }).Delete()
```

- **Es fa tot o res.** Si hi ha un error a mitges, no queda cap canvi.
- La funció d'`Update` no pot canviar la clau primària: dona `ErrBadRow`.
- `clients.By("").Delete()` buida la taula. No hi ha cap avís.
- `Delete` no compta els registres que cauen [en cascada](06-relacions.md#esborrar-en-cascada).
- Un camp `unique` no es pot repetir ni un moment. Per sumar 1 a tots, comenceu pel
  més gran: `By("posicio").Reverse().Update(...)`.

## Reutilitzar consultes

Cada mètode retorna una consulta nova i no toca l'anterior. Es poden guardar a
mitges i completar-les segons convingui:

```go
func cercar(clients *goisam.Store[Client], ciutat string, nomésActius bool) ([]Client, error) {
	q := clients.By("ciutat")
	if ciutat != "" {
		q = q.Eq(ciutat)
	}
	if nomésActius {
		q = q.Where(func(c *Client) bool { return !c.Baixa })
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

type Llibre struct {
	ID    int     `goisam:"id,key,serial"`
	Titol string  `goisam:"titol"`
	Autor string  `goisam:"autor,index=autor_any:1"`
	Any   int     `goisam:"any,index=autor_any:2,index"`
	ISBN  *string `goisam:"isbn,unique"`
}

func mostra(què string, q goisam.Query[Llibre]) {
	fmt.Println(què)
	for l, err := range q.All() {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("  %d  %s (%s)\n", l.Any, l.Titol, l.Autor)
	}
}

func main() {
	dir, err := os.MkdirTemp("", "llibres")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "llibres.db"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	llibres, err := goisam.OpenStore[Llibre](db, "llibres")
	if err != nil {
		log.Fatal(err)
	}
	isbn := "978-84-297-0000-0"
	err = llibres.Insert(
		&Llibre{Titol: "La plaça del Diamant", Autor: "Rodoreda", Any: 1962, ISBN: &isbn},
		&Llibre{Titol: "Bearn", Autor: "Villalonga", Any: 1956},
		&Llibre{Titol: "Mirall trencat", Autor: "Rodoreda", Any: 1974},
		&Llibre{Titol: "Incerta glòria", Autor: "Sales", Any: 1956},
		&Llibre{Titol: "Aloma", Autor: "Rodoreda", Any: 1938},
	)
	if err != nil {
		log.Fatal(err)
	}

	mostra("De Rodoreda, per any:", llibres.By("autor_any").Eq("Rodoreda"))
	mostra("De Rodoreda, des de 1960:", llibres.By("autor_any").From("Rodoreda", 1960).To("Rodoreda"))
	mostra("Entre 1950 i 1969:", llibres.By("any").From(1950).To(1969))
	mostra("El més nou:", llibres.By("any").Reverse().Limit(1))
	mostra("Amb ISBN:", llibres.By("isbn").After(nil))
	mostra("Títols curts, alfabèticament:", llibres.
		Where(func(l *Llibre) bool { return len(l.Titol) < 15 }).
		OrderBy(goisam.Asc(func(l *Llibre) string { return l.Titol })))
}
```

Escriu:

```text
De Rodoreda, per any:
  1938  Aloma (Rodoreda)
  1962  La plaça del Diamant (Rodoreda)
  1974  Mirall trencat (Rodoreda)
De Rodoreda, des de 1960:
  1962  La plaça del Diamant (Rodoreda)
  1974  Mirall trencat (Rodoreda)
Entre 1950 i 1969:
  1956  Bearn (Villalonga)
  1956  Incerta glòria (Sales)
  1962  La plaça del Diamant (Rodoreda)
El més nou:
  1974  Mirall trencat (Rodoreda)
Amb ISBN:
  1962  La plaça del Diamant (Rodoreda)
Títols curts, alfabèticament:
  1938  Aloma (Rodoreda)
  1956  Bearn (Villalonga)
  1974  Mirall trencat (Rodoreda)
```

Següent: [Transaccions](05-transaccions.md).
