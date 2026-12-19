package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jncss/goisam"
)

// Avis és un error que s'ha d'ensenyar a qui omple el formulari.
type Avis string

func (a Avis) Error() string { return string(a) }

type Client struct {
	ID     int64   `goisam:"id,key,serial"`
	Nom    string  `goisam:"nom,index:text"`
	Correu *string `goisam:"correu,unique:text"` // nil si no en té: diversos poden no tenir-ne
	Ciutat string  `goisam:"ciutat"`
}

// Validate el crida goisam abans de desar.
func (c *Client) Validate() error {
	c.Nom = strings.TrimSpace(c.Nom)
	c.Ciutat = strings.TrimSpace(c.Ciutat)
	if c.Nom == "" {
		return Avis("Falta el nom.")
	}
	if len(c.Nom) > 200 {
		return Avis("El nom és massa llarg.")
	}
	if c.Correu != nil {
		correu := strings.TrimSpace(*c.Correu)
		c.Correu = &correu
		switch {
		case correu == "":
			c.Correu = nil
		case !strings.Contains(correu, "@") || len(correu) > 200:
			return Avis("El correu no és correcte.")
		}
	}
	return nil
}

type Factura struct {
	ID       int64     `goisam:"id,key,serial"`
	ClientID int64     `goisam:"client,index=client_data:1,ref=clients"`
	Data     time.Time `goisam:"data,index:desc,index=client_data:2:desc"`
	Total    int64     `goisam:"total"` // en cèntims
}

type Linia struct {
	FacturaID int64  `goisam:"factura,key:1,ref=factures:cascade"`
	Num       int    `goisam:"num,key:2"`
	Concepte  string `goisam:"concepte"`
	Quantitat int64  `goisam:"quantitat"`
	Preu      int64  `goisam:"preu"` // d'una unitat, en cèntims
}

func (l *Linia) Import() int64 { return l.Quantitat * l.Preu }

func (l *Linia) Validate() error {
	l.Concepte = strings.TrimSpace(l.Concepte)
	switch {
	case l.Concepte == "":
		return Avis(fmt.Sprintf("Falta el concepte de la línia %d.", l.Num))
	case l.Quantitat < 1 || l.Quantitat > 1_000_000:
		return Avis(fmt.Sprintf("La quantitat de la línia %d no és correcta.", l.Num))
	case l.Preu < 0 || l.Preu > 1_000_000_00:
		return Avis(fmt.Sprintf("El preu de la línia %d no és correcte.", l.Num))
	}
	return nil
}

// Botiga és totes les taules. Les regles que en toquen més d'una són aquí, i no a
// la part web.
type Botiga struct {
	goisam.Tables[Botiga]
	Clients  *goisam.Store[Client]  `goisam:"clients"`
	Factures *goisam.Store[Factura] `goisam:"factures"`
	Linies   *goisam.Store[Linia]   `goisam:"linies"`
}

// Facturar desa la factura i les línies, o res.
func (b *Botiga) Facturar(clientID int64, data time.Time, linies []Linia) (Factura, error) {
	f := Factura{ClientID: clientID, Data: data}
	if len(linies) == 0 {
		return f, Avis("La factura no té cap línia.")
	}
	err := b.Update(func(b *Botiga) error {
		for _, l := range linies {
			f.Total += l.Import()
		}
		if err := b.Factures.Insert(&f); err != nil {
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

// FacturaClient és una factura amb el nom del client, per als llistats.
type FacturaClient struct {
	Factura
	Nom string
}

// UltimesFactures retorna fins a n factures, de la més nova a la més antiga. Si
// despres no és 0, les que van després d'aquella. Diu també si n'hi ha més.
func (b *Botiga) UltimesFactures(n int, despres int64) (out []FacturaClient, mes bool, err error) {
	err = b.View(func(b *Botiga) error {
		q := b.Factures.By("data")
		if despres != 0 {
			f, err := b.Factures.Get(despres)
			if err != nil {
				return err
			}
			q = q.After(f.Data, f.ID)
		}
		for f, err := range q.Limit(n + 1).All() {
			if err != nil {
				return err
			}
			if len(out) == n {
				mes = true
				break
			}
			c, err := b.Clients.Get(f.ClientID)
			if err != nil {
				return err
			}
			out = append(out, FacturaClient{f, c.Nom})
		}
		return nil
	})
	return out, mes, err
}

// Facturat és el que s'ha facturat a un client.
type Facturat struct {
	Client   Client
	Factures int
	Total    int64
}

// MillorsClients retorna els n clients a qui s'ha facturat més, del primer a
// l'últim, i el total de tots.
func (b *Botiga) MillorsClients(n int) (out []Facturat, total int64, err error) {
	err = b.View(func(b *Botiga) error {
		grups, err := goisam.GroupBy(b.Factures.By(""),
			func(f *Factura) int64 { return f.ClientID },
			func(f *Factura) int64 { return f.Total })
		if err != nil {
			return err
		}
		slices.SortStableFunc(grups, func(x, y goisam.Group[int64, int64]) int { return cmp.Compare(y.Sum, x.Sum) })
		for i, g := range grups {
			total += g.Sum
			if i >= n {
				continue
			}
			c, err := b.Clients.Get(g.Key)
			if err != nil {
				return err
			}
			out = append(out, Facturat{c, g.Count, g.Sum})
		}
		return nil
	})
	return out, total, err
}
