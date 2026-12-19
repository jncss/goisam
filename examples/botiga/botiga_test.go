package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jncss/goisam"
)

func novaBotiga(t *testing.T) *Botiga {
	t.Helper()
	db, err := goisam.Open(filepath.Join(t.TempDir(), "botiga.db"), &goisam.Options{NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	b, err := goisam.OpenAll[Botiga](db)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// navega fa peticions a la web i comprova el que respon.
type navega struct {
	t   *testing.T
	srv *httptest.Server
}

func (n navega) mira(resp *http.Response, err error, codi int, textos ...string) string {
	n.t.Helper()
	if err != nil {
		n.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		n.t.Fatal(err)
	}
	if resp.StatusCode != codi {
		n.t.Fatalf("%s: codi %d, volia %d\n%s", resp.Request.URL, resp.StatusCode, codi, body)
	}
	for _, text := range textos {
		if !strings.Contains(string(body), text) {
			n.t.Fatalf("%s: falta %q\n%s", resp.Request.URL, text, body)
		}
	}
	return string(body)
}

func (n navega) get(ruta string, codi int, textos ...string) string {
	n.t.Helper()
	resp, err := http.Get(n.srv.URL + ruta)
	return n.mira(resp, err, codi, textos...)
}

// post envia un formulari, i segueix la redirecció si tot va bé.
func (n navega) post(ruta string, dades url.Values, codi int, textos ...string) string {
	n.t.Helper()
	resp, err := http.PostForm(n.srv.URL+ruta, dades)
	return n.mira(resp, err, codi, textos...)
}

func TestWeb(t *testing.T) {
	b := novaBotiga(t)
	srv := httptest.NewServer(novaWeb(b))
	defer srv.Close()
	n := navega{t, srv}

	n.get("/", 200, "No hi ha cap client.")
	n.get("/clients/nou", 200)
	client := func(nom, correu string) url.Values {
		return url.Values{"nom": {nom}, "correu": {correu}, "ciutat": {"Vic"}}
	}
	n.post("/clients/nou", client("  Àngels Puig ", "angels@exemple.cat"), 200, "<h1>Àngels Puig</h1>", "No en té cap")
	n.post("/clients/nou", client("Biel <b>", ""), 200, "<h1>Biel &lt;b&gt;</h1>")
	n.post("/clients/nou", client("Carla", ""), 200) // dos sense correu
	n.post("/clients/nou", client(" ", ""), 422, "Falta el nom.")
	n.post("/clients/nou", client("Altra", "ANGELS@exemple.cat"), 422, "ja és d&#39;un altre client", `value="Altra"`)
	if s := n.get("/?cerca=ang", 200, "Àngels Puig"); strings.Contains(s, "Carla") {
		t.Fatal(s)
	}
	n.get("/?cerca=zzz", 200, "que comenci per «zzz»")

	n.get("/clients/1/editar", 200, `value="angels@exemple.cat"`)
	n.post("/clients/1/editar", client("Àngels Pla", ""), 200, "Àngels Pla")
	n.post("/clients/1/editar", client("", ""), 422, "Falta el nom.")
	n.post("/clients/99/editar", client("x", ""), 404)
	if c, err := b.Clients.Get(1); err != nil || c.Nom != "Àngels Pla" || c.Correu != nil {
		t.Fatal(c, err)
	}

	factura := func(camps ...string) url.Values {
		v := url.Values{}
		for i, c := range camps {
			nom := []string{"concepte", "quantitat", "preu"}[i%3]
			v[nom] = append(v[nom], c)
		}
		return v
	}
	n.get("/clients/1/factura", 200, "Factura nova per a Àngels Pla")
	n.post("/clients/1/factura", factura(), 422, "no té cap línia")
	n.post("/clients/1/factura", factura("Taula", "dos", "10"), 422, "no és un número", `value="dos"`)
	n.post("/clients/1/factura", factura("Taula", "1", "1", "", "1", "10"), 422, "Falta el concepte de la línia 2")
	n.post("/clients/99/factura", factura("Taula", "1", "10"), 404)
	n.get("/factures", 200, "No hi ha cap factura")
	n.get("/resum", 200, "Encara no hi ha cap factura")
	n.post("/clients/1/factura", factura("Cadira", "4", "49,50", "", "", "", "Taula", "1", "1200"), 200,
		"Cadira", "198,00 €", "1.200,00 €", "1.398,00 €")
	n.get("/factures", 200, "Àngels Pla", "1.398,00 €")
	n.get("/clients/1", 200, "1.398,00 €")
	n.get("/resum", 200, "Àngels Pla", "1.398,00 €")

	n.post("/clients/1/esborrar", nil, 409, "té factures")
	n.post("/factures/1/esborrar", nil, 200, "No hi ha cap factura")
	if k, err := b.Linies.By("").Count(); err != nil || k != 0 {
		t.Fatal(k, err)
	}
	n.post("/clients/1/esborrar", nil, 200)
	for _, ruta := range []string{"/clients/1", "/factures/1", "/clients/x", "/res", "/factures?despres=x", "/factures?despres=9"} {
		n.get(ruta, 404)
	}

	req, _ := http.NewRequest("POST", srv.URL+"/clients/2/esborrar", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := http.DefaultClient.Do(req)
	n.mira(resp, err, 403)
}

func TestUltimesFactures(t *testing.T) {
	b := novaBotiga(t)
	c := Client{Nom: "Anna"}
	if err := b.Clients.Insert(&c); err != nil {
		t.Fatal(err)
	}
	dia := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 10 {
		// Cada data surt dos cops: l'ordre no pot dependre només d'ella.
		if _, err := b.Facturar(c.ID, dia.AddDate(0, 0, i/2), []Linia{{Concepte: "x", Quantitat: 1, Preu: 100}}); err != nil {
			t.Fatal(err)
		}
	}
	var ids []int64
	var despres int64
	for mes := true; mes; {
		var llista []FacturaClient
		var err error
		if llista, mes, err = b.UltimesFactures(3, despres); err != nil {
			t.Fatal(err)
		}
		for _, f := range llista {
			ids = append(ids, f.ID)
			despres = f.ID
		}
	}
	if got := fmt.Sprint(ids); got != "[9 10 7 8 5 6 3 4 1 2]" {
		t.Fatal(got)
	}
	var avis Avis
	if _, err := b.Facturar(c.ID, dia, []Linia{{Concepte: "x", Quantitat: 1}, {Concepte: "y"}}); !errors.As(err, &avis) {
		t.Fatal(err)
	}
	if n, err := b.Factures.By("").Count(); err != nil || n != 10 {
		t.Fatal("la factura a mitges no s'havia de desar", n, err)
	}
}

func TestDiners(t *testing.T) {
	for in, want := range map[string]int64{"12": 1200, "12,5": 1250, "12.05": 1205, "0": 0, "1200,": 120000} {
		if got, ok := centims(in); !ok || got != want {
			t.Errorf("centims(%q) = %d, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", ",5", "-1", "+1", "1.234,50", "1,234", "x", "1e3", "9999999999999"} {
		if got, ok := centims(in); ok {
			t.Errorf("centims(%q) = %d", in, got)
		}
	}
	for in, want := range map[int64]string{0: "0,00 €", 5: "0,05 €", 123456789: "1.234.567,89 €", -100000: "-1.000,00 €"} {
		if got := euros(in); got != want {
			t.Errorf("euros(%d) = %q", in, got)
		}
	}
}

func TestFerCopies(t *testing.T) {
	db, err := goisam.Open(filepath.Join(t.TempDir(), "botiga.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	carpeta := t.TempDir()
	ctx, atura := context.WithCancel(context.Background())
	acabat := make(chan struct{})
	go func() {
		defer close(acabat)
		ferCopies(ctx, db, carpeta, 10*time.Millisecond)
	}()
	fetes := 0
	for limit := time.Now().Add(20 * time.Second); fetes < 3 && time.Now().Before(limit); time.Sleep(5 * time.Millisecond) {
		noms, _ := filepath.Glob(filepath.Join(carpeta, "botiga-*.db"))
		fetes = len(noms)
	}
	atura()
	<-acabat
	if fetes < 3 {
		t.Fatalf("només ha fet %d còpies", fetes)
	}
}

func TestMillorsClients(t *testing.T) {
	b := novaBotiga(t)
	for i, preus := range [][]int64{{100}, {300, 50}, {}, {200, 10, 5}} {
		c := Client{Nom: fmt.Sprint("client ", i+1)}
		if err := b.Clients.Insert(&c); err != nil {
			t.Fatal(err)
		}
		for _, p := range preus {
			if _, err := b.Facturar(c.ID, time.Now(), []Linia{{Concepte: "x", Quantitat: 1, Preu: p}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for n, vol := range map[int]string{0: "", 2: "2:2:350 4:3:215 ", 9: "2:2:350 4:3:215 1:1:100 "} {
		millors, total, err := b.MillorsClients(n)
		if err != nil || total != 665 {
			t.Fatal(total, err)
		}
		s := ""
		for _, m := range millors {
			s += fmt.Sprintf("%d:%d:%d ", m.Client.ID, m.Factures, m.Total)
		}
		if s != vol {
			t.Errorf("%d: %q, volia %q", n, s, vol)
		}
	}
}
