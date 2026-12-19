package main

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jncss/goisam"
)

const (
	perPage  = 20
	maxLines = 8 // rows of the invoice form
)

//go:embed templates
var files embed.FS

var templates = func() map[string]*template.Template {
	funcs := template.FuncMap{
		"euros": euros,
		"date":  func(t time.Time) string { return t.Local().Format("02/01/2006") },
	}
	m := map[string]*template.Template{}
	for _, name := range []string{"clients", "client", "clientform", "invoices", "invoice", "invoiceform", "summary", "error"} {
		m[name] = template.Must(template.New("base.html").Funcs(funcs).
			ParseFS(files, "templates/base.html", "templates/"+name+".html"))
	}
	return m
}()

type web struct{ b *Shop }

func newWeb(b *Shop) http.Handler {
	s := &web{b}
	mux := http.NewServeMux()
	// Each page returns an error, and what to say about it is decided in a single
	// place.
	handle := func(path string, f func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if err := f(w, r); err != nil {
				showError(w, r, err)
			}
		})
	}
	handle("GET /{$}", s.clients)
	handle("GET /clients/new", s.newClient)
	handle("POST /clients/new", s.newClient)
	handle("GET /clients/{id}", s.client)
	handle("GET /clients/{id}/edit", s.editClient)
	handle("POST /clients/{id}/edit", s.editClient)
	handle("POST /clients/{id}/delete", s.deleteClient)
	handle("GET /clients/{id}/invoice", s.newInvoice)
	handle("POST /clients/{id}/invoice", s.newInvoice)
	handle("GET /invoices", s.invoices)
	handle("GET /summary", s.summary)
	handle("GET /invoices/{id}", s.invoice)
	handle("POST /invoices/{id}/delete", s.deleteInvoice)
	return sameOrigin(mux)
}

// sameOrigin does not let another website send forms to this one.
func sameOrigin(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site := r.Header.Get("Sec-Fetch-Site")
		if r.Method != http.MethodGet && site != "" && site != "same-origin" && site != "none" {
			http.Error(w, "request from another website", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

var errNoPage = errors.New("this page does not exist")

func showError(w http.ResponseWriter, r *http.Request, err error) {
	code, text := http.StatusInternalServerError, "There was an error. Please try again."
	switch {
	case errors.Is(err, goisam.ErrNotFound), errors.Is(err, errNoPage):
		code, text = http.StatusNotFound, "Not found."
	default:
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	}
	if err := show(w, code, "error", text); err != nil {
		log.Print(err)
	}
}

// show prepares the whole page before sending it: if it fails, it is still
// possible to answer with an error.
func show(w http.ResponseWriter, code int, page string, data any) error {
	var buf bytes.Buffer
	if err := templates[page].Execute(&buf, data); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	buf.WriteTo(w)
	return nil
}

func idOf(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, errNoPage
	}
	return id, nil
}

// ---------------------------------------------------------------- clients

func (s *web) clients(w http.ResponseWriter, r *http.Request) error {
	search := strings.TrimSpace(r.FormValue("search"))
	// Prefix("") gives all the names, in alphabetical order.
	clients, err := s.b.Clients.By("name").Prefix(search).Limit(perPage + 1).Slice()
	if err != nil {
		return err
	}
	more := len(clients) > perPage
	if more {
		clients = clients[:perPage]
	}
	return show(w, http.StatusOK, "clients", map[string]any{"Search": search, "Clients": clients, "More": more})
}

// clientForm is what the form shows: the data and, if needed, what is wrong
// with it.
type clientForm struct {
	Client
	Notice string
}

func (f clientForm) EmailText() string {
	if f.Email == nil {
		return ""
	}
	return *f.Email
}

func readClient(r *http.Request, c *Client) {
	email := r.FormValue("email")
	c.Name, c.City, c.Email = r.FormValue("name"), r.FormValue("city"), &email // Validate fixes it
}

// saveClient answers depending on how saving c went.
func saveClient(w http.ResponseWriter, r *http.Request, c *Client, err error) error {
	var notice Notice
	var conflict *goisam.ConflictError
	switch {
	case err == nil:
		http.Redirect(w, r, fmt.Sprintf("/clients/%d", c.ID), http.StatusSeeOther)
		return nil
	case errors.As(err, &notice):
	case errors.As(err, &conflict) && conflict.Index == "email":
		notice = "This email already belongs to another client."
	default:
		return err
	}
	return show(w, http.StatusUnprocessableEntity, "clientform", clientForm{*c, string(notice)})
}

func (s *web) newClient(w http.ResponseWriter, r *http.Request) error {
	if r.Method == http.MethodGet {
		return show(w, http.StatusOK, "clientform", clientForm{})
	}
	var c Client
	readClient(r, &c)
	return saveClient(w, r, &c, s.b.Clients.Insert(&c))
}

func (s *web) editClient(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r)
	if err != nil {
		return err
	}
	if r.Method == http.MethodGet {
		c, err := s.b.Clients.Get(id)
		if err != nil {
			return err
		}
		return show(w, http.StatusOK, "clientform", clientForm{Client: c})
	}
	// The form is read before Modify: while a slow browser sends it, nobody else
	// could write.
	if err := r.ParseForm(); err != nil {
		return err
	}
	// The fields that the form does not have are kept, even if somebody else
	// changes them at the same time.
	var c Client
	err = s.b.Clients.Modify(func(saved *Client) {
		readClient(r, saved)
		c = *saved // to show it again if it is not valid
	}, id)
	return saveClient(w, r, &c, err)
}

func (s *web) client(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r)
	if err != nil {
		return err
	}
	return s.showClient(w, http.StatusOK, id, "")
}

func (s *web) showClient(w http.ResponseWriter, code int, id int64, notice string) error {
	var data struct {
		clientForm
		Invoices []Invoice
	}
	data.Notice = notice
	err := s.b.View(func(b *Shop) (err error) {
		if data.Client, err = b.Clients.Get(id); err != nil {
			return err
		}
		data.Invoices, err = b.Invoices.By("client_date").Eq(id).Limit(100).Slice()
		return err
	})
	if err != nil {
		return err
	}
	return show(w, code, "client", data)
}

func (s *web) deleteClient(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r)
	if err != nil {
		return err
	}
	err = s.b.Clients.Delete(id)
	if errors.Is(err, goisam.ErrInUse) {
		return s.showClient(w, http.StatusConflict, id, "It cannot be deleted: it has invoices.")
	}
	if err != nil {
		return err
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return nil
}

// ---------------------------------------------------------------- invoices

func (s *web) invoices(w http.ResponseWriter, r *http.Request) error {
	var after int64
	if v := r.FormValue("after"); v != "" {
		var err error
		if after, err = strconv.ParseInt(v, 10, 64); err != nil {
			return errNoPage
		}
	}
	list, more, err := s.b.LatestInvoices(perPage, after)
	if err != nil {
		return err
	}
	var last int64
	if more {
		last = list[len(list)-1].ID
	}
	return show(w, http.StatusOK, "invoices", map[string]any{"Invoices": list, "Last": last})
}

func (s *web) summary(w http.ResponseWriter, r *http.Request) error {
	top, total, err := s.b.TopClients(10)
	if err != nil {
		return err
	}
	return show(w, http.StatusOK, "summary", map[string]any{"Top": top, "Total": total})
}

func (s *web) invoice(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r)
	if err != nil {
		return err
	}
	var data struct {
		Invoice Invoice
		Client  Client
		Lines   []Line
	}
	err = s.b.View(func(b *Shop) (err error) {
		if data.Invoice, err = b.Invoices.Get(id); err != nil {
			return err
		}
		if data.Client, err = b.Clients.Get(data.Invoice.ClientID); err != nil {
			return err
		}
		data.Lines, err = b.Lines.By("").Eq(id).Slice()
		return err
	})
	if err != nil {
		return err
	}
	return show(w, http.StatusOK, "invoice", data)
}

// lineRow is a row of the form, as it was typed.
type lineRow struct{ Description, Quantity, Price string }

func (s *web) newInvoice(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r)
	if err != nil {
		return err
	}
	c, err := s.b.Clients.Get(id)
	if err != nil {
		return err
	}
	data := struct {
		Client Client
		Rows   [maxLines]lineRow
		Notice string
	}{Client: c}
	if r.Method == http.MethodGet {
		return show(w, http.StatusOK, "invoiceform", data)
	}

	if err := r.ParseForm(); err != nil {
		return err
	}
	for i := range data.Rows {
		field := func(name string) string {
			if v := r.PostForm[name]; i < len(v) {
				return strings.TrimSpace(v[i])
			}
			return ""
		}
		data.Rows[i] = lineRow{field("description"), field("quantity"), field("price")}
	}
	lines, err := readLines(data.Rows[:])
	if err == nil {
		var f Invoice
		if f, err = s.b.Bill(id, time.Now(), lines); err == nil {
			http.Redirect(w, r, fmt.Sprintf("/invoices/%d", f.ID), http.StatusSeeOther)
			return nil
		}
	}
	var notice Notice
	switch {
	case errors.As(err, &notice):
	case errors.Is(err, goisam.ErrNoRef): // it was deleted while the form was being filled in
		return errNoPage
	default:
		return err
	}
	data.Notice = string(notice)
	return show(w, http.StatusUnprocessableEntity, "invoiceform", data)
}

// readLines converts the rows that are not empty. What does not depend on how
// it was typed is checked by Line.Validate.
func readLines(rows []lineRow) ([]Line, error) {
	var lines []Line
	for _, f := range rows {
		if f == (lineRow{}) {
			continue
		}
		num := len(lines) + 1
		quantity, err := strconv.ParseInt(f.Quantity, 10, 64)
		if err != nil {
			return nil, Notice(fmt.Sprintf("The quantity of line %d is not a number.", num))
		}
		price, ok := cents(f.Price)
		if !ok {
			return nil, Notice(fmt.Sprintf("The price of line %d is not correct.", num))
		}
		lines = append(lines, Line{Description: f.Description, Quantity: quantity, Price: price})
	}
	return lines, nil
}

func (s *web) deleteInvoice(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r)
	if err != nil {
		return err
	}
	if err := s.b.Invoices.Delete(id); err != nil { // the lines go in cascade
		return err
	}
	http.Redirect(w, r, "/invoices", http.StatusSeeOther)
	return nil
}

// ---------------------------------------------------------------- money

// euros writes an amount in cents as in most of Europe, like 1.234,50 €.
func euros(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	whole := strconv.FormatInt(c/100, 10)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "." + whole[i:]
	}
	return fmt.Sprintf("%s%s,%02d €", sign, whole, c%100)
}

// cents reads a price like 12, 12,5 or 12.50, without going through floats.
func cents(s string) (int64, bool) {
	whole, decimals, _ := strings.Cut(strings.ReplaceAll(s, ",", "."), ".")
	if len(decimals) > 2 || len(whole) > 12 {
		return 0, false
	}
	n, err := strconv.ParseUint(whole+decimals+"00"[len(decimals):], 10, 63)
	return int64(n), err == nil && whole != ""
}
