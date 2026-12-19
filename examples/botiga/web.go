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
	perPagina = 20
	maxLinies = 8 // files del formulari de factura
)

//go:embed plantilles
var fitxers embed.FS

var plantilles = func() map[string]*template.Template {
	funcs := template.FuncMap{
		"euros": euros,
		"data":  func(t time.Time) string { return t.Local().Format("02/01/2006") },
	}
	m := map[string]*template.Template{}
	for _, nom := range []string{"clients", "client", "clientform", "factures", "factura", "facturaform", "resum", "error"} {
		m[nom] = template.Must(template.New("base.html").Funcs(funcs).
			ParseFS(fitxers, "plantilles/base.html", "plantilles/"+nom+".html"))
	}
	return m
}()

type web struct{ b *Botiga }

func novaWeb(b *Botiga) http.Handler {
	s := &web{b}
	mux := http.NewServeMux()
	// Cada pàgina retorna un error, i es decideix en un sol lloc què se'n diu.
	handle := func(ruta string, f func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(ruta, func(w http.ResponseWriter, r *http.Request) {
			if err := f(w, r); err != nil {
				mostraError(w, r, err)
			}
		})
	}
	handle("GET /{$}", s.clients)
	handle("GET /clients/nou", s.clientNou)
	handle("POST /clients/nou", s.clientNou)
	handle("GET /clients/{id}", s.client)
	handle("GET /clients/{id}/editar", s.clientEditar)
	handle("POST /clients/{id}/editar", s.clientEditar)
	handle("POST /clients/{id}/esborrar", s.clientEsborrar)
	handle("GET /clients/{id}/factura", s.facturaNova)
	handle("POST /clients/{id}/factura", s.facturaNova)
	handle("GET /factures", s.factures)
	handle("GET /resum", s.resum)
	handle("GET /factures/{id}", s.factura)
	handle("POST /factures/{id}/esborrar", s.facturaEsborrar)
	return mateixOrigen(mux)
}

// mateixOrigen no deixa que una altra web enviï formularis a aquesta.
func mateixOrigen(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lloc := r.Header.Get("Sec-Fetch-Site")
		if r.Method != http.MethodGet && lloc != "" && lloc != "same-origin" && lloc != "none" {
			http.Error(w, "petició des d'una altra web", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

var errNoTrobat = errors.New("aquesta pàgina no existeix")

func mostraError(w http.ResponseWriter, r *http.Request, err error) {
	codi, text := http.StatusInternalServerError, "Hi ha hagut un error. Torneu-ho a provar."
	switch {
	case errors.Is(err, goisam.ErrNotFound), errors.Is(err, errNoTrobat):
		codi, text = http.StatusNotFound, "No s'ha trobat."
	default:
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	}
	if err := mostra(w, codi, "error", text); err != nil {
		log.Print(err)
	}
}

// mostra prepara tota la pàgina abans d'enviar-la: si falla, encara es pot
// respondre amb un error.
func mostra(w http.ResponseWriter, codi int, plantilla string, dades any) error {
	var buf bytes.Buffer
	if err := plantilles[plantilla].Execute(&buf, dades); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(codi)
	buf.WriteTo(w)
	return nil
}

func idDe(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, errNoTrobat
	}
	return id, nil
}

// ---------------------------------------------------------------- clients

func (s *web) clients(w http.ResponseWriter, r *http.Request) error {
	cerca := strings.TrimSpace(r.FormValue("cerca"))
	// Prefix("") dona tots els noms, per ordre alfabètic.
	clients, err := s.b.Clients.By("nom").Prefix(cerca).Limit(perPagina + 1).Slice()
	if err != nil {
		return err
	}
	mes := len(clients) > perPagina
	if mes {
		clients = clients[:perPagina]
	}
	return mostra(w, http.StatusOK, "clients", map[string]any{"Cerca": cerca, "Clients": clients, "Mes": mes})
}

// formClient és el que ensenya el formulari: les dades i, si cal, què hi falla.
type formClient struct {
	Client
	Avis string
}

func (f formClient) TextCorreu() string {
	if f.Correu == nil {
		return ""
	}
	return *f.Correu
}

func llegeixClient(r *http.Request, c *Client) {
	correu := r.FormValue("correu")
	c.Nom, c.Ciutat, c.Correu = r.FormValue("nom"), r.FormValue("ciutat"), &correu // Validate ho arregla
}

// desaClient respon segons com ha anat desar c.
func desaClient(w http.ResponseWriter, r *http.Request, c *Client, err error) error {
	var avis Avis
	var conflicte *goisam.ConflictError
	switch {
	case err == nil:
		http.Redirect(w, r, fmt.Sprintf("/clients/%d", c.ID), http.StatusSeeOther)
		return nil
	case errors.As(err, &avis):
	case errors.As(err, &conflicte) && conflicte.Index == "correu":
		avis = "Aquest correu ja és d'un altre client."
	default:
		return err
	}
	return mostra(w, http.StatusUnprocessableEntity, "clientform", formClient{*c, string(avis)})
}

func (s *web) clientNou(w http.ResponseWriter, r *http.Request) error {
	if r.Method == http.MethodGet {
		return mostra(w, http.StatusOK, "clientform", formClient{})
	}
	var c Client
	llegeixClient(r, &c)
	return desaClient(w, r, &c, s.b.Clients.Insert(&c))
}

func (s *web) clientEditar(w http.ResponseWriter, r *http.Request) error {
	id, err := idDe(r)
	if err != nil {
		return err
	}
	if r.Method == http.MethodGet {
		c, err := s.b.Clients.Get(id)
		if err != nil {
			return err
		}
		return mostra(w, http.StatusOK, "clientform", formClient{Client: c})
	}
	// Es llegeix i es desa en la mateixa transacció: els camps que el formulari no
	// té es conserven, encara que algú altre els canviï alhora.
	var c Client
	err = s.b.Update(func(b *Botiga) error {
		var err error
		if c, err = b.Clients.Get(id); err != nil {
			return err
		}
		llegeixClient(r, &c)
		return b.Clients.Update(&c)
	})
	return desaClient(w, r, &c, err)
}

func (s *web) client(w http.ResponseWriter, r *http.Request) error {
	id, err := idDe(r)
	if err != nil {
		return err
	}
	return s.mostraClient(w, http.StatusOK, id, "")
}

func (s *web) mostraClient(w http.ResponseWriter, codi int, id int64, avis string) error {
	var dades struct {
		formClient
		Factures []Factura
	}
	dades.Avis = avis
	err := s.b.View(func(b *Botiga) (err error) {
		if dades.Client, err = b.Clients.Get(id); err != nil {
			return err
		}
		dades.Factures, err = b.Factures.By("client_data").Eq(id).Limit(100).Slice()
		return err
	})
	if err != nil {
		return err
	}
	return mostra(w, codi, "client", dades)
}

func (s *web) clientEsborrar(w http.ResponseWriter, r *http.Request) error {
	id, err := idDe(r)
	if err != nil {
		return err
	}
	err = s.b.Clients.Delete(id)
	if errors.Is(err, goisam.ErrInUse) {
		return s.mostraClient(w, http.StatusConflict, id, "No es pot esborrar: té factures.")
	}
	if err != nil {
		return err
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return nil
}

// ---------------------------------------------------------------- factures

func (s *web) factures(w http.ResponseWriter, r *http.Request) error {
	var despres int64
	if v := r.FormValue("despres"); v != "" {
		var err error
		if despres, err = strconv.ParseInt(v, 10, 64); err != nil {
			return errNoTrobat
		}
	}
	llista, mes, err := s.b.UltimesFactures(perPagina, despres)
	if err != nil {
		return err
	}
	var ultima int64
	if mes {
		ultima = llista[len(llista)-1].ID
	}
	return mostra(w, http.StatusOK, "factures", map[string]any{"Factures": llista, "Ultima": ultima})
}

func (s *web) resum(w http.ResponseWriter, r *http.Request) error {
	millors, total, err := s.b.MillorsClients(10)
	if err != nil {
		return err
	}
	return mostra(w, http.StatusOK, "resum", map[string]any{"Millors": millors, "Total": total})
}

func (s *web) factura(w http.ResponseWriter, r *http.Request) error {
	id, err := idDe(r)
	if err != nil {
		return err
	}
	var dades struct {
		Factura Factura
		Client  Client
		Linies  []Linia
	}
	err = s.b.View(func(b *Botiga) (err error) {
		if dades.Factura, err = b.Factures.Get(id); err != nil {
			return err
		}
		if dades.Client, err = b.Clients.Get(dades.Factura.ClientID); err != nil {
			return err
		}
		dades.Linies, err = b.Linies.By("").Eq(id).Slice()
		return err
	})
	if err != nil {
		return err
	}
	return mostra(w, http.StatusOK, "factura", dades)
}

// filaLinia és una fila del formulari, tal com s'ha escrit.
type filaLinia struct{ Concepte, Quantitat, Preu string }

func (s *web) facturaNova(w http.ResponseWriter, r *http.Request) error {
	id, err := idDe(r)
	if err != nil {
		return err
	}
	c, err := s.b.Clients.Get(id)
	if err != nil {
		return err
	}
	dades := struct {
		Client Client
		Files  [maxLinies]filaLinia
		Avis   string
	}{Client: c}
	if r.Method == http.MethodGet {
		return mostra(w, http.StatusOK, "facturaform", dades)
	}

	if err := r.ParseForm(); err != nil {
		return err
	}
	for i := range dades.Files {
		camp := func(nom string) string {
			if v := r.PostForm[nom]; i < len(v) {
				return strings.TrimSpace(v[i])
			}
			return ""
		}
		dades.Files[i] = filaLinia{camp("concepte"), camp("quantitat"), camp("preu")}
	}
	linies, err := llegeixLinies(dades.Files[:])
	if err == nil {
		var f Factura
		if f, err = s.b.Facturar(id, time.Now(), linies); err == nil {
			http.Redirect(w, r, fmt.Sprintf("/factures/%d", f.ID), http.StatusSeeOther)
			return nil
		}
	}
	var avis Avis
	switch {
	case errors.As(err, &avis):
	case errors.Is(err, goisam.ErrNoRef): // l'han esborrat mentre s'omplia
		return errNoTrobat
	default:
		return err
	}
	dades.Avis = string(avis)
	return mostra(w, http.StatusUnprocessableEntity, "facturaform", dades)
}

// llegeixLinies converteix les files que no són buides. El que no depèn de com
// s'ha escrit ho comprova Linia.Validate.
func llegeixLinies(files []filaLinia) ([]Linia, error) {
	var linies []Linia
	for _, f := range files {
		if f == (filaLinia{}) {
			continue
		}
		num := len(linies) + 1
		quantitat, err := strconv.ParseInt(f.Quantitat, 10, 64)
		if err != nil {
			return nil, Avis(fmt.Sprintf("La quantitat de la línia %d no és un número.", num))
		}
		preu, ok := centims(f.Preu)
		if !ok {
			return nil, Avis(fmt.Sprintf("El preu de la línia %d no és correcte.", num))
		}
		linies = append(linies, Linia{Concepte: f.Concepte, Quantitat: quantitat, Preu: preu})
	}
	return linies, nil
}

func (s *web) facturaEsborrar(w http.ResponseWriter, r *http.Request) error {
	id, err := idDe(r)
	if err != nil {
		return err
	}
	if err := s.b.Factures.Delete(id); err != nil { // les línies cauen en cascada
		return err
	}
	http.Redirect(w, r, "/factures", http.StatusSeeOther)
	return nil
}

// ---------------------------------------------------------------- diners

// euros escriu un import en cèntims, com 1.234,50 €.
func euros(c int64) string {
	signe := ""
	if c < 0 {
		signe, c = "-", -c
	}
	enters := strconv.FormatInt(c/100, 10)
	for i := len(enters) - 3; i > 0; i -= 3 {
		enters = enters[:i] + "." + enters[i:]
	}
	return fmt.Sprintf("%s%s,%02d €", signe, enters, c%100)
}

// centims llegeix un preu com 12, 12,5 o 12.50, sense passar per decimals.
func centims(s string) (int64, bool) {
	enters, decimals, _ := strings.Cut(strings.ReplaceAll(s, ",", "."), ".")
	if len(decimals) > 2 || len(enters) > 12 {
		return 0, false
	}
	n, err := strconv.ParseUint(enters+decimals+"00"[len(decimals):], 10, 63)
	return int64(n), err == nil && enters != ""
}
