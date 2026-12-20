# 3. Desar i llegir registres

[English](../en/03-records.md) · **Català** · [Español](../es/03-records.md)

| Mètode | Si ja existeix | Si no existeix |
|---|---|---|
| `Insert` | `ErrDuplicate` | L'afegeix |
| `Update` | El substitueix | `ErrNotFound` |
| `Modify` | El canvia | `ErrNotFound` |
| `Upsert` | El substitueix | L'afegeix |
| `Delete` | L'esborra, o `ErrInUse` si un altre hi fa [referència](06-relations.md#referències) | `ErrNotFound` |
| `Get` | El retorna | `ErrNotFound` |

«Existeix» vol dir que hi ha un registre amb la mateixa clau primària.

## Inserir

```go
anna := Client{Name: "Anna", City: "Girona", Since: time.Now()}
if err := clients.Insert(&anna); err != nil {
	return err
}
fmt.Println(anna.ID) // el número assignat
```

Se li passa l'adreça perquè hi pugui escriure el número. Accepta diversos
registres, i **els insereix tots o cap**:

```go
var recs []*Client
for _, name := range []string{"Biel", "Carla", "David"} {
	recs = append(recs, &Client{Name: name, City: "Vic"})
}
err := clients.Insert(recs...)
```

Inserir-los junts és moltíssim més ràpid que d'un en un, perquè només s'espera el
disc un cop. Vegeu [Velocitat](07-file.md#velocitat).

## Llegir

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

Si la clau té diversos camps, es donen tots en ordre:

```go
line, err := lines.Get(invoiceID, 1)
```

Per saber només si un registre hi és, sense llegir-lo, hi ha `Exists`:
`ok, err := clients.Exists(7)`.

`Get` retorna una còpia: modificar-la no canvia la base de dades fins que crideu
`Update`.

## Modificar

Per canviar alguna cosa d'un registre que ja està desat, el millor és `Modify`. El llegeix, el
dona a la funció i el desa tal com ella el deixa:

```go
err := clients.Modify(func(c *Client) { c.City = "Olot" }, 7)
```

Ningú més no el pot canviar mentrestant, i per tant no es perd cap canvi d'una altra
goroutine. La funció no ha de fer servir la base de dades. Si ha de mirar alguna altra cosa, o
s'ha de poder fer enrere, feu-ho en [una transacció](05-transactions.md).

`Update` substitueix el registre sencer. Serveix per quan ja el teniu complet:

```go
c, err := clients.Get(7)
if err != nil {
	return err
}
c.City = "Olot"
err = clients.Update(&c)
```

Si en féssiu un de nou amb només l'ID i la ciutat, la resta de camps quedarien a zero. I si una
altra goroutine modifiqués el mateix client entre el `Get` i l'`Update`, es perdria el seu
canvi.

La clau primària no es pot modificar: `Modify` dona `ErrBadRow`. Cal esborrar el registre i
inserir-ne un altre, dins d'una transacció.

## Inserir o modificar

`Upsert` va bé per carregar dades que poden venir repetides, com quan se
sincronitza amb un altre sistema:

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

## Esborrar

```go
err := clients.Delete(7)
if errors.Is(err, goisam.ErrNotFound) {
	err = nil // ja no hi era
}
```

Per modificar o esborrar molts registres alhora, vegeu
[Consultes](04-queries.md#modificar-i-esborrar-en-bloc).

## Repetits

`ErrDuplicate` surt tant si es repeteix la clau primària com un camp `unique`. Per
saber quin, demaneu el `goisam.ConflictError` que porta l'error:

```go
taxID := "12345678Z"
err := clients.Insert(&Client{Name: "Eva", TaxID: &taxID})
var c *goisam.ConflictError
if errors.As(err, &c) && c.Index == "taxid" {
	return fmt.Errorf("tax ID %v belongs to another client", c.Values[0])
}
```

Vegeu [Saber què ha fallat](08-errors.md#saber-què-ha-fallat).

## Validar abans de desar

Si l'estructura té un mètode `Validate() error`, goisam el crida abans de desar cada
registre, i no el desa si retorna un error. Així la regla és en un sol lloc:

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
	Price int64  `goisam:"price"` // en cèntims
}

var ErrPrice = errors.New("the price cannot be negative")

func (p *Product) Validate() error {
	p.Name = strings.TrimSpace(p.Name) // també pot arreglar el registre
	if p.Name == "" {
		return fmt.Errorf("product %q has no name", p.Code)
	}
	if p.Price < 0 {
		return ErrPrice
	}
	return nil
}

// El compilador comprova que la signatura sigui la bona.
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

	// També en una consulta: no en modifica cap.
	_, err = products.By("").Update(func(p *Product) { p.Price -= 5000 })
	fmt.Println(errors.Is(err, ErrPrice))
	return nil
}
```

Escriu:

```text
"Chair"
goisam: invalid record: product "A2" has no name
true
true
```

- Es crida a `Insert`, `Update`, `Modify`, `Upsert` i l'`Update` d'una consulta. Si es desen
  diversos registres alhora, `Insert`, `Update` i `Upsert` els validen tots abans de
  desar-ne cap.
- No es crida en llegir ni en esborrar, i els registres que ja hi havia no es
  revisen. Tampoc amb les [taules sense estructures](10-dynamic-tables.md) ni amb
  `goisam load`.
- En inserir, un camp `serial` encara val 0.
- No hi feu servir la base de dades. Per comprovar que un altre registre existeix hi
  ha les [referències](06-relations.md#referències).
- Si ve d'una estructura incrustada, també es crida, tret que la vostra en tingui un
  de propi: llavors l'heu de cridar vosaltres.

Següent: [Consultes](04-queries.md).
