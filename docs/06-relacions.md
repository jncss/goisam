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
	db       *goisam.DB
	Clients  *goisam.Store[Client]
	Factures *goisam.Store[Factura]
	Linies   *goisam.Store[Linia]
}

func Obrir(path string) (*Botiga, error) {
	db, err := goisam.Open(path, nil)
	if err != nil {
		return nil, err
	}
	b := &Botiga{db: db}
	var e1, e2, e3 error
	b.Clients, e1 = goisam.OpenStore[Client](db, "clients")
	b.Factures, e2 = goisam.OpenStore[Factura](db, "factures")
	b.Linies, e3 = goisam.OpenStore[Linia](db, "linies")
	if err := errors.Join(e1, e2, e3); err != nil {
		db.Close()
		return nil, err
	}
	return b, nil
}

func (b *Botiga) Tancar() error { return b.db.Close() }

// with retorna la mateixa botiga dins d'una transacció.
func (b *Botiga) with(tx *goisam.Tx) *Botiga {
	return &Botiga{b.db, b.Clients.With(tx), b.Factures.With(tx), b.Linies.With(tx)}
}

// Facturar desa la factura i les línies, o res.
func (b *Botiga) Facturar(clientID int64, linies ...Linia) (Factura, error) {
	f := Factura{ClientID: clientID}
	err := b.db.Update(func(tx *goisam.Tx) error {
		b := b.with(tx)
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
	return b.db.Update(func(tx *goisam.Tx) error {
		b := b.with(tx)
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
	return b.db.Update(func(tx *goisam.Tx) error {
		b := b.with(tx)
		if _, err := b.Linies.By("").Eq(id).Delete(); err != nil {
			return err
		}
		return b.Factures.Delete(id)
	})
}

// Llistat escriu cada factura amb el nom del client i les línies.
func (b *Botiga) Llistat() error {
	return b.db.View(func(tx *goisam.Tx) error {
		b := b.with(tx)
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
	b, err := Obrir(filepath.Join(dir, "botiga.db"))
	if err != nil {
		return err
	}
	defer b.Tancar()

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
línies que queden: 2
```

El que val la pena copiar-ne:

- **Una estructura amb totes les taules**, i un mètode `with` que les passa totes a
  la transacció. Així no us en deixareu cap.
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
