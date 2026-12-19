# 6. Relacionar taules

[English](../en/06-relations.md) · **Català** · [Español](../es/06-relations.md)

Una relació és un camp amb la clau de l'altra taula, i un índex per trobar-los. No hi
ha `JOIN`: com que tot passa dins del mateix procés, fer una cerca per cada registre
costa microsegons, i un bucle és la manera normal de relacionar taules.

| Relació | Com es fa |
|---|---|
| Un client té moltes factures | `Invoice.ClientID` amb `index` i `ref=clients` |
| Una factura té moltes línies | `Line` amb clau `(InvoiceID, Num)` i `ref=invoices:cascade`: no cal índex |
| Molts amb molts | Una taula a part amb els dos identificadors a la clau |

## Referències

Amb `ref=taula`, goisam comprova que l'altre registre existeixi:

```go
type Order struct {
	ID       int64  `goisam:"id,key,serial"`
	ClientID int64  `goisam:"client,index,ref=clients"`
	Agent    *int64 `goisam:"agent,index,ref=clients"` // pot ser nil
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

- **El camp** ha de tenir `index` o `unique`, o ser el primer de la clau primària. Si
  no, esborrar un client obligaria a mirar totes les comandes.
- **L'altra taula** ha de tenir una clau primària d'un sol camp, del mateix tipus. Pot
  ser la mateixa taula: `Boss *int64` amb `ref=employees`.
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
type InvoiceLine struct {
	InvoiceID   int64  `goisam:"invoice,key:1,ref=invoices:cascade"`
	Num         int    `goisam:"num,key:2"`
	Description string `goisam:"description"`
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
	ID   int64  `goisam:"id,key,serial"`
	Name string `goisam:"name"`
}

type Invoice struct {
	ID       int64 `goisam:"id,key,serial"`
	ClientID int64 `goisam:"client,index,ref=clients"`
	Total    int64 `goisam:"total"` // en cèntims
}

type Line struct {
	InvoiceID   int64  `goisam:"invoice,key:1,ref=invoices:cascade"`
	Num         int    `goisam:"num,key:2"`
	Description string `goisam:"description"`
	Amount      int64  `goisam:"amount"`
}

// Shop reuneix les taules, i fa passar les regles per un sol lloc.
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients"`
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`
	Lines    *goisam.Store[Line]    `goisam:"lines"`
}

// Bill desa la factura i les línies, o res. Si el client no existeix, la
// referència fa fallar l'Insert.
func (s *Shop) Bill(clientID int64, lines ...Line) (Invoice, error) {
	inv := Invoice{ClientID: clientID}
	err := s.Update(func(s *Shop) error {
		for _, l := range lines {
			inv.Total += l.Amount
		}
		if err := s.Invoices.Insert(&inv); err != nil { // omple inv.ID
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

// Redo substitueix una factura per una de nova. Com que Bill continua aquesta
// transacció, si falla es conserva l'antiga.
func (s *Shop) Redo(id int64, lines ...Line) (inv Invoice, err error) {
	err = s.Update(func(s *Shop) error {
		old, err := s.Invoices.Get(id)
		if err != nil {
			return err
		}
		if err := s.Invoices.Delete(id); err != nil { // i les línies
			return err
		}
		inv, err = s.Bill(old.ClientID, lines...)
		return err
	})
	return inv, err
}

// List escriu cada factura amb el nom del client i les línies.
func (s *Shop) List() error {
	return s.View(func(s *Shop) error {
		for inv, err := range s.Invoices.All() {
			if err != nil {
				return err
			}
			c, err := s.Clients.Get(inv.ClientID)
			if err != nil {
				return err
			}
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

Escriu:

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

El que val la pena copiar-ne:

- **Una estructura amb totes les taules.** `OpenAll` les obre, i `s.Update` i `s.View`
  les donen dins d'una transacció. Vegeu
  [Transaccions](05-transactions.md#sense-with-openall).
- **Funcions fetes d'altres funcions.** `Redo` crida `Bill`, que també es
  pot cridar sola.
- **Les referències als tags.** Així no hi ha manera de deixar una factura sense
  client, ni una línia sense factura, encara que el programa s'equivoqui.
- **La resta de regles, a les vostres funcions**, dins d'una transacció.
- **El total desat a la factura.** Es calcula un sol cop, quan es crea.

## Molts amb molts

Un alumne va a molts cursos, i un curs té molts alumnes:

```go
type Enrollment struct {
	StudentID int64 `goisam:"student,key:1,ref=students:cascade"`
	CourseID  int64 `goisam:"course,key:2,index,ref=courses:cascade"`
}

enrollments, err := goisam.OpenStore[Enrollment](db, "enrollments")
if err != nil {
	return err
}
courses, err := enrollments.By("").Eq(7).Slice()        // els cursos de l'alumne 7
students, err := enrollments.By("course").Eq(3).Slice() // els alumnes del curs 3
```

La clau impedeix matricular el mateix alumne dos cops al mateix curs. Si s'esborra
l'alumne o el curs, la matrícula desapareix.

## Totals i agrupacions

Per sumar o comptar per grups hi ha [`GroupBy`](04-queries.md#sumar-i-agrupar). Per a la
resta, un bucle i un mapa:

```go
latest := map[int64]time.Time{} // l'última factura de cada client
for inv, err := range invoices.All() {
	if err != nil {
		return err
	}
	if inv.Date.After(latest[inv.ClientID]) {
		latest[inv.ClientID] = inv.Date
	}
}
```

Si la taula és gran i un total es consulta sovint, deseu-lo en un camp del client i
actualitzeu-lo a la mateixa transacció que la factura.

Següent: [El fitxer](07-file.md).
