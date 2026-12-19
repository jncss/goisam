# 6. Relacionar taules

goisam no té `JOIN` ni claus foranes: una relació és un camp amb la clau de l'altra
taula, i un índex per trobar-los. Com que tot passa dins del mateix procés, fer una
cerca per cada registre costa microsegons, i un bucle és la manera normal de
relacionar taules.

| Relació | Com es fa |
|---|---|
| Un client té moltes factures | `Factura.ClientID` amb `index` |
| Una factura té moltes línies | `Linia` amb clau `(FacturaID, Num)`: no cal índex |
| Molts amb molts | Una taula a part amb els dos identificadors a la clau |

## Un exemple complet

Clients, factures i línies. Crea una factura amb les seves línies, la consulta i no
deixa esborrar un client que en tingui.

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
	ID  int64  `goisam:"id,key,serial"`
	Nom string `goisam:"nom"`
}

type Factura struct {
	ID       int64 `goisam:"id,key,serial"`
	ClientID int64 `goisam:"client,index"`
	Total    int64 `goisam:"total"` // en cèntims
}

type Linia struct {
	FacturaID int64  `goisam:"factura,key:1"`
	Num       int    `goisam:"num,key:2"`
	Concepte  string `goisam:"concepte"`
	Import    int64  `goisam:"import"`
}

// Botiga reuneix les taules, i fa passar les regles per un sol lloc.
type Botiga struct {
	goisam.Tables[Botiga]
	Clients  *goisam.Store[Client]  `goisam:"clients"`
	Factures *goisam.Store[Factura] `goisam:"factures"`
	Linies   *goisam.Store[Linia]   `goisam:"linies"`
}

// Facturar desa la factura i les línies, o res.
func (b *Botiga) Facturar(clientID int64, linies ...Linia) (Factura, error) {
	f := Factura{ClientID: clientID}
	err := b.Update(func(b *Botiga) error {
		if _, err := b.Clients.Get(clientID); err != nil {
			return fmt.Errorf("client %d: %w", clientID, err)
		}
		for _, l := range linies {
			f.Total += l.Import
		}
		if err := b.Factures.Insert(&f); err != nil { // omple f.ID
			return err
		}
		for i, l := range linies {
			l.FacturaID, l.Num = f.ID, i+1
			if err := b.Linies.Insert(&l); err != nil {
				return err
			}
		}
		return nil
	})
	return f, err
}

var ErrTeFactures = errors.New("el client té factures")

// EsborrarClient no deixa factures sense client.
func (b *Botiga) EsborrarClient(id int64) error {
	return b.Update(func(b *Botiga) error {
		n, err := b.Factures.By("client").Eq(id).Limit(1).Count()
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrTeFactures
		}
		return b.Clients.Delete(id)
	})
}

// EsborrarFactura n'esborra també les línies.
func (b *Botiga) EsborrarFactura(id int64) error {
	return b.Update(func(b *Botiga) error {
		if _, err := b.Linies.By("").Eq(id).Delete(); err != nil {
			return err
		}
		return b.Factures.Delete(id)
	})
}

// Baixa esborra el client i tot el que té. Com que EsborrarFactura i
// EsborrarClient continuen aquesta transacció, es fa tot o res.
func (b *Botiga) Baixa(id int64) error {
	return b.Update(func(b *Botiga) error {
		factures, err := b.Factures.By("client").Eq(id).Slice()
		if err != nil {
			return err
		}
		for _, f := range factures {
			if err := b.EsborrarFactura(f.ID); err != nil {
				return err
			}
		}
		return b.EsborrarClient(id)
	})
}

// Llistat escriu cada factura amb el nom del client i les línies.
func (b *Botiga) Llistat() error {
	return b.View(func(b *Botiga) error {
		for f, err := range b.Factures.All() {
			if err != nil {
				return err
			}
			c, err := b.Clients.Get(f.ClientID)
			if err != nil {
				return err
			}
			fmt.Printf("Factura %d, %s: %.2f €\n", f.ID, c.Nom, float64(f.Total)/100)
			for l, err := range b.Linies.By("").Eq(f.ID).All() {
				if err != nil {
					return err
				}
				fmt.Printf("  %d. %s: %.2f €\n", l.Num, l.Concepte, float64(l.Import)/100)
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
	dir, err := os.MkdirTemp("", "botiga")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "botiga.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()
	b, err := goisam.OpenAll[Botiga](db)
	if err != nil {
		return err
	}

	anna, biel := Client{Nom: "Anna"}, Client{Nom: "Biel"}
	if err := b.Clients.Insert(&anna, &biel); err != nil {
		return err
	}
	if _, err := b.Facturar(anna.ID, Linia{Concepte: "Cadira", Import: 4950}, Linia{Concepte: "Taula", Import: 12000}); err != nil {
		return err
	}
	f, err := b.Facturar(biel.ID, Linia{Concepte: "Llum", Import: 2500})
	if err != nil {
		return err
	}
	if err := b.Llistat(); err != nil {
		return err
	}

	_, err = b.Facturar(99, Linia{Concepte: "Res", Import: 1})
	fmt.Println("client que no existeix:", errors.Is(err, goisam.ErrNotFound))
	fmt.Println("esborrar l'Anna:", b.EsborrarClient(anna.ID))
	fmt.Println("esborrar la factura del Biel:", b.EsborrarFactura(f.ID))
	fmt.Println("esborrar el Biel:", b.EsborrarClient(biel.ID))
	fmt.Println("donar de baixa l'Anna:", b.Baixa(anna.ID))
	n, err := b.Linies.By("").Count()
	fmt.Println("línies que queden:", n)
	return err
}
```

Escriu:

```text
Factura 1, Anna: 169.50 €
  1. Cadira: 49.50 €
  2. Taula: 120.00 €
Factura 2, Biel: 25.00 €
  1. Llum: 25.00 €
client que no existeix: true
esborrar l'Anna: el client té factures
esborrar la factura del Biel: <nil>
esborrar el Biel: <nil>
donar de baixa l'Anna: <nil>
línies que queden: 0
```

El que val la pena copiar-ne:

- **Una estructura amb totes les taules.** `OpenAll` les obre, i `b.Update` i `b.View`
  les donen dins d'una transacció. Vegeu
  [Transaccions](05-transaccions.md#sense-with-openall).
- **Funcions fetes d'altres funcions.** `Baixa` crida `EsborrarFactura` i
  `EsborrarClient`, que també es poden cridar soles.
- **Les regles a les vostres funcions.** goisam no comprova que el client d'una
  factura existeixi; ho fa `Facturar`, dins de la mateixa transacció.
- **El total desat a la factura.** Es calcula un sol cop, quan es crea.

## Molts amb molts

Un alumne va a molts cursos, i un curs té molts alumnes:

```go
type Matricula struct {
	AlumneID int64 `goisam:"alumne,key:1"`
	CursID   int64 `goisam:"curs,key:2,index"`
}

matricules, err := goisam.OpenStore[Matricula](db, "matricules")
if err != nil {
	return err
}
cursos, err := matricules.By("").Eq(7).Slice()      // els cursos de l'alumne 7
alumnes, err := matricules.By("curs").Eq(3).Slice() // els alumnes del curs 3
```

La clau impedeix matricular el mateix alumne dos cops al mateix curs.

## Totals i agrupacions

Es fan amb un mapa:

```go
perClient := map[int64]int64{}
for f, err := range factures.All() {
	if err != nil {
		return err
	}
	perClient[f.ClientID] += f.Total
}
```

Si la taula és gran i el total es consulta sovint, deseu-lo en un camp del client i
actualitzeu-lo a la mateixa transacció que la factura.

Següent: [El fitxer](07-fitxer.md).
