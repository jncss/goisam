# 6. Relacionar taules

Una relació és un camp amb la clau de l'altra taula, i un índex per trobar-los. No hi
ha `JOIN`: com que tot passa dins del mateix procés, fer una cerca per cada registre
costa microsegons, i un bucle és la manera normal de relacionar taules.

| Relació | Com es fa |
|---|---|
| Un client té moltes factures | `Factura.ClientID` amb `index` i `ref=clients` |
| Una factura té moltes línies | `Linia` amb clau `(FacturaID, Num)` i `ref=factures:cascade`: no cal índex |
| Molts amb molts | Una taula a part amb els dos identificadors a la clau |

## Referències

Amb `ref=taula`, goisam comprova que l'altre registre existeixi:

```go
type Comanda struct {
	ID       int64  `goisam:"id,key,serial"`
	ClientID int64  `goisam:"client,index,ref=clients"`
	Agent    *int64 `goisam:"agent,index,ref=clients"` // pot ser nil
}

comandes, err := goisam.OpenStore[Comanda](db, "comandes")
if err != nil {
	return err
}
err = comandes.Insert(&Comanda{ClientID: 99})
if errors.Is(err, goisam.ErrNoRef) {
	fmt.Println("no hi ha cap client 99")
}
err = clients.Delete(7)
if errors.Is(err, goisam.ErrInUse) {
	fmt.Println("el client 7 té comandes")
}
```

- **El camp** ha de tenir `index` o `unique`, o ser el primer de la clau primària. Si
  no, esborrar un client obligaria a mirar totes les comandes.
- **L'altra taula** ha de tenir una clau primària d'un sol camp, del mateix tipus. Pot
  ser la mateixa taula: `Cap *int64` amb `ref=empleats`.
- **Si pot faltar**, feu servir un punter. El `0` no vol dir «cap»: es buscaria el
  registre 0.
- **L'ordre compta.** Primer s'insereix el client i després la comanda, i s'esborren
  al revés. Els que esborra alhora el `Delete` d'una consulta es poden referir els uns
  als altres, en qualsevol ordre.
- **En obrir les taules**, `OpenStore` necessita que l'altra ja existeixi. `OpenAll`
  accepta qualsevol ordre.
- **En una taula amb dades**, afegir `ref` les comprova totes. Si alguna no ho
  compleix, dona `ErrNoRef` i no canvia res.

### Esborrar en cascada

Les línies no tenen sentit sense la factura. Amb `:cascade`, en esborrar la factura
s'esborren soles:

```go
type LiniaFactura struct {
	FacturaID int64  `goisam:"factura,key:1,ref=factures:cascade"`
	Num       int    `goisam:"num,key:2"`
	Concepte  string `goisam:"concepte"`
}
```

- El tag va a la taula que **desapareix**, i diu de qui depèn.
- La cascada continua: si altres registres depenen de les línies, també cauen.
- És tot o res. Si algun dels que han de caure té una referència sense `cascade`,
  dona `ErrInUse` i no s'esborra res.
- No hi ha cap avís de quants n'esborra. Poseu-lo on el registre és una part de
  l'altre, com les línies, i no on és una cosa per si mateixa, com les factures
  d'un client.
- Els registres que cauen es tenen en compte tots alhora abans d'esborrar-ne cap: si
  en són milions, cal memòria per a les seves claus.

## Un exemple complet

Clients, factures i línies. Crea una factura amb les seves línies, la consulta i la
refà. Les línies cauen amb la factura, però un client que en té no es pot esborrar.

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
	ClientID int64 `goisam:"client,index,ref=clients"`
	Total    int64 `goisam:"total"` // en cèntims
}

type Linia struct {
	FacturaID int64  `goisam:"factura,key:1,ref=factures:cascade"`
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

// Facturar desa la factura i les línies, o res. Si el client no existeix, la
// referència fa fallar l'Insert.
func (b *Botiga) Facturar(clientID int64, linies ...Linia) (Factura, error) {
	f := Factura{ClientID: clientID}
	err := b.Update(func(b *Botiga) error {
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

// Refer substitueix una factura per una de nova. Com que Facturar continua aquesta
// transacció, si falla es conserva l'antiga.
func (b *Botiga) Refer(id int64, linies ...Linia) (nova Factura, err error) {
	err = b.Update(func(b *Botiga) error {
		antiga, err := b.Factures.Get(id)
		if err != nil {
			return err
		}
		if err := b.Factures.Delete(id); err != nil { // i les línies
			return err
		}
		nova, err = b.Facturar(antiga.ClientID, linies...)
		return err
	})
	return nova, err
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
	fmt.Println("client que no existeix:", errors.Is(err, goisam.ErrNoRef))
	err = b.Clients.Delete(anna.ID)
	fmt.Println("l'Anna té factures:", errors.Is(err, goisam.ErrInUse))
	fmt.Println("esborrar la factura del Biel:", b.Factures.Delete(f.ID))
	fmt.Println("esborrar el Biel:", b.Clients.Delete(biel.ID))
	nova, err := b.Refer(1, Linia{Concepte: "Cadira", Import: 4500})
	if err != nil {
		return err
	}
	fmt.Printf("factura refeta: la %d, de %.2f €\n", nova.ID, float64(nova.Total)/100)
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
l'Anna té factures: true
esborrar la factura del Biel: <nil>
esborrar el Biel: <nil>
factura refeta: la 3, de 45.00 €
línies que queden: 1
```

El que val la pena copiar-ne:

- **Una estructura amb totes les taules.** `OpenAll` les obre, i `b.Update` i `b.View`
  les donen dins d'una transacció. Vegeu
  [Transaccions](05-transaccions.md#sense-with-openall).
- **Funcions fetes d'altres funcions.** `Refer` crida `Facturar`, que també es
  pot cridar sola.
- **Les referències als tags.** Així no hi ha manera de deixar una factura sense
  client, ni una línia sense factura, encara que el programa s'equivoqui.
- **La resta de regles, a les vostres funcions**, dins d'una transacció.
- **El total desat a la factura.** Es calcula un sol cop, quan es crea.

## Molts amb molts

Un alumne va a molts cursos, i un curs té molts alumnes:

```go
type Matricula struct {
	AlumneID int64 `goisam:"alumne,key:1,ref=alumnes:cascade"`
	CursID   int64 `goisam:"curs,key:2,index,ref=cursos:cascade"`
}

matricules, err := goisam.OpenStore[Matricula](db, "matricules")
if err != nil {
	return err
}
cursos, err := matricules.By("").Eq(7).Slice()      // els cursos de l'alumne 7
alumnes, err := matricules.By("curs").Eq(3).Slice() // els alumnes del curs 3
```

La clau impedeix matricular el mateix alumne dos cops al mateix curs. Si s'esborra
l'alumne o el curs, la matrícula desapareix.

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
