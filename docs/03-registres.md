# 3. Desar i llegir registres

| Mètode | Si ja existeix | Si no existeix |
|---|---|---|
| `Insert` | `ErrDuplicate` | L'afegeix |
| `Update` | El substitueix | `ErrNotFound` |
| `Upsert` | El substitueix | L'afegeix |
| `Delete` | L'esborra | `ErrNotFound`, o `ErrInUse` si un altre hi fa [referència](06-relacions.md#referències) |
| `Get` | El retorna | `ErrNotFound` |

«Existeix» vol dir que hi ha un registre amb la mateixa clau primària.

## Inserir

```go
anna := Client{Nom: "Anna", Ciutat: "Girona", Alta: time.Now()}
if err := clients.Insert(&anna); err != nil {
	return err
}
fmt.Println(anna.ID) // el número assignat
```

Se li passa l'adreça perquè hi pugui escriure el número. Accepta diversos
registres, i **els insereix tots o cap**:

```go
var nous []*Client
for _, nom := range []string{"Biel", "Carla", "David"} {
	nous = append(nous, &Client{Nom: nom, Ciutat: "Vic"})
}
err := clients.Insert(nous...)
```

Inserir-los junts és moltíssim més ràpid que d'un en un, perquè només s'espera el
disc un cop. Vegeu [Velocitat](07-fitxer.md#velocitat).

## Llegir

```go
c, err := clients.Get(7)
if errors.Is(err, goisam.ErrNotFound) {
	fmt.Println("no hi ha cap client 7")
	return nil
}
if err != nil {
	return err
}
fmt.Println(c.Nom)
```

Si la clau té diversos camps, es donen tots en ordre:

```go
linia, err := linies.Get(facturaID, 1)
```

`Get` retorna una còpia: modificar-la no canvia la base de dades fins que crideu
`Update`.

## Modificar

```go
c, err := clients.Get(7)
if err != nil {
	return err
}
c.Ciutat = "Olot"
err = clients.Update(&c)
```

`Update` substitueix el registre sencer. Per això cal llegir-lo primer: si en
féssiu un de nou amb només l'ID i la ciutat, la resta de camps quedarien a zero.

Entre el `Get` i l'`Update`, una altra goroutine podria haver modificat el mateix
client, i es perdria el seu canvi. Si pot passar, feu-ho en
[una transacció](05-transaccions.md), o amb una consulta, que ja ho és:

```go
_, err := clients.By("").Eq(7).Update(func(c *Client) { c.Ciutat = "Olot" })
```

La clau primària no es pot modificar. Cal esborrar el registre i inserir-ne un
altre, dins d'una transacció.

## Inserir o modificar

`Upsert` va bé per carregar dades que poden venir repetides, com quan se
sincronitza amb un altre sistema:

```go
type Producte struct {
	Codi string `goisam:"codi,key"`
	Nom  string `goisam:"nom"`
}

productes, err := goisam.OpenStore[Producte](db, "productes")
if err != nil {
	return err
}
err = productes.Upsert(&Producte{"A1", "Cadira"}, &Producte{"A2", "Taula"})
```

## Esborrar

```go
err := clients.Delete(7)
if errors.Is(err, goisam.ErrNotFound) {
	err = nil // ja no hi era
}
```

Per modificar o esborrar molts registres alhora, vegeu
[Consultes](04-consultes.md#modificar-i-esborrar-en-bloc).

## Repetits

`ErrDuplicate` surt tant si es repeteix la clau primària com un camp `unique`. Per
saber quin, demaneu el `goisam.ConflictError` que porta l'error:

```go
nif := "12345678Z"
err := clients.Insert(&Client{Nom: "Eva", NIF: &nif})
var c *goisam.ConflictError
if errors.As(err, &c) && c.Index == "nif" {
	return fmt.Errorf("el NIF %v ja és d'un altre client", c.Values[0])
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

type Producte struct {
	Codi string `goisam:"codi,key"`
	Nom  string `goisam:"nom"`
	Preu int64  `goisam:"preu"` // en cèntims
}

var ErrPreu = errors.New("el preu no pot ser negatiu")

func (p *Producte) Validate() error {
	p.Nom = strings.TrimSpace(p.Nom) // també pot arreglar el registre
	if p.Nom == "" {
		return fmt.Errorf("el producte %q no té nom", p.Codi)
	}
	if p.Preu < 0 {
		return ErrPreu
	}
	return nil
}

// El compilador comprova que la signatura sigui la bona.
var _ goisam.Validator = (*Producte)(nil)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "productes")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "productes.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()
	productes, err := goisam.OpenStore[Producte](db, "productes")
	if err != nil {
		return err
	}

	if err := productes.Insert(&Producte{"A1", "  Cadira ", 4950}); err != nil {
		return err
	}
	p, err := productes.Get("A1")
	if err != nil {
		return err
	}
	fmt.Printf("%q\n", p.Nom)

	err = productes.Insert(&Producte{"A2", "", 100})
	fmt.Println(err)
	fmt.Println(errors.Is(err, goisam.ErrInvalid))

	// També en una consulta: no en modifica cap.
	_, err = productes.By("").Update(func(p *Producte) { p.Preu -= 5000 })
	fmt.Println(errors.Is(err, ErrPreu))
	return nil
}
```

Escriu:

```text
"Cadira"
goisam: registre no vàlid: el producte "A2" no té nom
true
true
```

- Es crida a `Insert`, `Update`, `Upsert` i l'`Update` d'una consulta. Si es desen
  diversos registres alhora, `Insert`, `Update` i `Upsert` els validen tots abans de
  desar-ne cap.
- No es crida en llegir ni en esborrar, i els registres que ja hi havia no es
  revisen. Tampoc amb les [taules sense estructures](10-taules-dinamiques.md) ni amb
  `goisam load`.
- En inserir, un camp `serial` encara val 0.
- No hi feu servir la base de dades. Per comprovar que un altre registre existeix hi
  ha les [referències](06-relacions.md#referències).
- Si ve d'una estructura incrustada, també es crida, tret que la vostra en tingui un
  de propi: llavors l'heu de cridar vosaltres.

Següent: [Consultes](04-consultes.md).
