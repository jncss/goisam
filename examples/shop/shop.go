package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jncss/goisam"
)

// Notice is an error that must be shown to whoever is filling in the form.
type Notice string

func (a Notice) Error() string { return string(a) }

type Client struct {
	ID    int64   `goisam:"id,key,serial"`
	Name  string  `goisam:"name,index:text"`
	Email *string `goisam:"email,unique:text"` // nil if there is none: several clients can have none
	City  string  `goisam:"city"`
}

// Validate is called by goisam before saving.
func (c *Client) Validate() error {
	c.Name = strings.TrimSpace(c.Name)
	c.City = strings.TrimSpace(c.City)
	if c.Name == "" {
		return Notice("The name is missing.")
	}
	if len(c.Name) > 200 {
		return Notice("The name is too long.")
	}
	if c.Email != nil {
		email := strings.TrimSpace(*c.Email)
		c.Email = &email
		switch {
		case email == "":
			c.Email = nil
		case !strings.Contains(email, "@") || len(email) > 200:
			return Notice("The email is not correct.")
		}
	}
	return nil
}

type Invoice struct {
	ID       int64     `goisam:"id,key,serial"`
	ClientID int64     `goisam:"client,index=client_date:1,ref=clients"`
	Date     time.Time `goisam:"date,index:desc,index=client_date:2:desc"`
	Total    int64     `goisam:"total"` // in cents
}

type Line struct {
	InvoiceID   int64  `goisam:"invoice,key:1,ref=invoices:cascade"`
	Num         int    `goisam:"num,key:2"`
	Description string `goisam:"description"`
	Quantity    int64  `goisam:"quantity"`
	Price       int64  `goisam:"price"` // of one unit, in cents
}

func (l *Line) Amount() int64 { return l.Quantity * l.Price }

func (l *Line) Validate() error {
	l.Description = strings.TrimSpace(l.Description)
	switch {
	case l.Description == "":
		return Notice(fmt.Sprintf("The description of line %d is missing.", l.Num))
	case l.Quantity < 1 || l.Quantity > 1_000_000:
		return Notice(fmt.Sprintf("The quantity of line %d is not correct.", l.Num))
	case l.Price < 0 || l.Price > 1_000_000_00:
		return Notice(fmt.Sprintf("The price of line %d is not correct.", l.Num))
	}
	return nil
}

// Shop is all the tables. The rules that involve more than one are here, and
// not in the web part.
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients"`
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`
	Lines    *goisam.Store[Line]    `goisam:"lines"`
}

// Bill saves the invoice and its lines, or nothing.
func (b *Shop) Bill(clientID int64, date time.Time, lines []Line) (Invoice, error) {
	f := Invoice{ClientID: clientID, Date: date}
	if len(lines) == 0 {
		return f, Notice("The invoice has no lines.")
	}
	err := b.Update(func(b *Shop) error {
		for _, l := range lines {
			f.Total += l.Amount()
		}
		if err := b.Invoices.Insert(&f); err != nil {
			return err
		}
		for i, l := range lines {
			l.InvoiceID, l.Num = f.ID, i+1
			if err := b.Lines.Insert(&l); err != nil {
				return err
			}
		}
		return nil
	})
	return f, err
}

// ClientInvoice is an invoice with the name of the client, for the lists.
type ClientInvoice struct {
	Invoice
	Name string
}

// LatestInvoices returns up to n invoices, from newest to oldest. If after is
// not 0, those that come after that one. It also tells whether there are more.
func (b *Shop) LatestInvoices(n int, after int64) (out []ClientInvoice, more bool, err error) {
	err = b.View(func(b *Shop) error {
		var last *Invoice // of the previous page; nil = from the beginning
		if after != 0 {
			f, err := b.Invoices.Get(after)
			if err != nil {
				return err
			}
			last = &f
		}
		for f, err := range b.Invoices.By("date").AfterRecord(last).Limit(n + 1).All() {
			if err != nil {
				return err
			}
			if len(out) == n {
				more = true
				break
			}
			c, err := b.Clients.Get(f.ClientID)
			if err != nil {
				return err
			}
			out = append(out, ClientInvoice{f, c.Name})
		}
		return nil
	})
	return out, more, err
}

// Billed is what has been billed to a client.
type Billed struct {
	Client   Client
	Invoices int
	Total    int64
}

// TopClients returns the n clients who have been billed the most, from first to
// last, and the total for all of them.
func (b *Shop) TopClients(n int) (out []Billed, total int64, err error) {
	err = b.View(func(b *Shop) error {
		groups, err := goisam.GroupBy(b.Invoices.By(""),
			func(f *Invoice) int64 { return f.ClientID },
			func(f *Invoice) int64 { return f.Total })
		if err != nil {
			return err
		}
		slices.SortStableFunc(groups, func(x, y goisam.Group[int64, int64]) int { return cmp.Compare(y.Sum, x.Sum) })
		for i, g := range groups {
			total += g.Sum
			if i >= n {
				continue
			}
			c, err := b.Clients.Get(g.Key)
			if err != nil {
				return err
			}
			out = append(out, Billed{c, g.Count, g.Sum})
		}
		return nil
	})
	return out, total, err
}
