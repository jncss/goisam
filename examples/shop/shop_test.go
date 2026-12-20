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

func newShop(t *testing.T) *Shop {
	t.Helper()
	db, err := goisam.Open(filepath.Join(t.TempDir(), "shop.db"), &goisam.Options{NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	b, err := goisam.OpenAll[Shop](db)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// browser makes requests to the web and checks what it answers.
type browser struct {
	t   *testing.T
	srv *httptest.Server
}

func (n browser) check(resp *http.Response, err error, code int, texts ...string) string {
	n.t.Helper()
	if err != nil {
		n.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		n.t.Fatal(err)
	}
	if resp.StatusCode != code {
		n.t.Fatalf("%s: code %d, want %d\n%s", resp.Request.URL, resp.StatusCode, code, body)
	}
	for _, text := range texts {
		if !strings.Contains(string(body), text) {
			n.t.Fatalf("%s: %q is missing\n%s", resp.Request.URL, text, body)
		}
	}
	return string(body)
}

func (n browser) get(path string, code int, texts ...string) string {
	n.t.Helper()
	resp, err := http.Get(n.srv.URL + path)
	return n.check(resp, err, code, texts...)
}

// post sends a form, and follows the redirect if all goes well.
func (n browser) post(path string, data url.Values, code int, texts ...string) string {
	n.t.Helper()
	resp, err := http.PostForm(n.srv.URL+path, data)
	return n.check(resp, err, code, texts...)
}

func TestWeb(t *testing.T) {
	b := newShop(t)
	srv := httptest.NewServer(newWeb(b))
	defer srv.Close()
	n := browser{t, srv}

	n.get("/", 200, "There are no clients")
	n.get("/clients/new", 200)
	client := func(name, email string) url.Values {
		return url.Values{"name": {name}, "email": {email}, "city": {"Vic"}}
	}
	n.post("/clients/new", client("  Àngels Puig ", "angels@example.cat"), 200, "<h1>Àngels Puig</h1>", "There are none")
	n.post("/clients/new", client("Biel <b>", ""), 200, "<h1>Biel &lt;b&gt;</h1>")
	n.post("/clients/new", client("Carla", ""), 200) // two without an email
	n.post("/clients/new", client(" ", ""), 422, "The name is missing.")
	n.post("/clients/new", client("Other", "ANGELS@example.cat"), 422, "belongs to another client", `value="Other"`)
	if s := n.get("/?search=ang", 200, "Àngels Puig"); strings.Contains(s, "Carla") {
		t.Fatal(s)
	}
	n.get("/?search=zzz", 200, "beginning with “zzz”")

	n.get("/clients/1/edit", 200, `value="angels@example.cat"`)
	n.post("/clients/1/edit", client("Àngels Pla", ""), 200, "Àngels Pla")
	n.post("/clients/1/edit", client("", ""), 422, "The name is missing.")
	n.post("/clients/99/edit", client("x", ""), 404)
	if c, err := b.Clients.Get(1); err != nil || c.Name != "Àngels Pla" || c.Email != nil {
		t.Fatal(c, err)
	}

	invoice := func(fields ...string) url.Values {
		v := url.Values{}
		for i, c := range fields {
			name := []string{"description", "quantity", "price"}[i%3]
			v[name] = append(v[name], c)
		}
		return v
	}
	n.get("/clients/1/invoice", 200, "New invoice for Àngels Pla")
	n.post("/clients/1/invoice", invoice(), 422, "has no lines")
	n.post("/clients/1/invoice", invoice("Table", "two", "10"), 422, "is not a number", `value="two"`)
	n.post("/clients/1/invoice", invoice("Table", "1", "1", "", "1", "10"), 422, "The description of line 2 is missing")
	n.post("/clients/99/invoice", invoice("Table", "1", "10"), 404)
	n.get("/invoices", 200, "There are no invoices")
	n.get("/summary", 200, "There are no invoices yet")
	n.post("/clients/1/invoice", invoice("Chair", "4", "49,50", "", "", "", "Table", "1", "1200"), 200,
		"Chair", "198,00 €", "1.200,00 €", "1.398,00 €")
	n.get("/invoices", 200, "Àngels Pla", "1.398,00 €")
	n.get("/clients/1", 200, "1.398,00 €")
	n.get("/summary", 200, "Àngels Pla", "1.398,00 €")

	n.post("/clients/1/delete", nil, 409, "has invoices")
	n.post("/invoices/1/delete", nil, 200, "There are no invoices")
	if k, err := b.Lines.By("").Count(); err != nil || k != 0 {
		t.Fatal(k, err)
	}
	n.post("/clients/1/delete", nil, 200)
	for _, path := range []string{"/clients/1", "/invoices/1", "/clients/x", "/nothing", "/invoices?after=x", "/invoices?after=9"} {
		n.get(path, 404)
	}

	req, _ := http.NewRequest("POST", srv.URL+"/clients/2/delete", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := http.DefaultClient.Do(req)
	n.check(resp, err, 403)
}

func TestLatestInvoices(t *testing.T) {
	b := newShop(t)
	c := Client{Name: "Anna"}
	if err := b.Clients.Insert(&c); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 10 {
		// Each date shows up twice: the order cannot depend on it alone.
		if _, err := b.Bill(c.ID, day.AddDate(0, 0, i/2), []Line{{Description: "x", Quantity: 1, Price: 100}}); err != nil {
			t.Fatal(err)
		}
	}
	var ids []int64
	var after int64
	for more := true; more; {
		var list []ClientInvoice
		var err error
		if list, more, err = b.LatestInvoices(3, after); err != nil {
			t.Fatal(err)
		}
		for _, f := range list {
			ids = append(ids, f.ID)
			after = f.ID
		}
	}
	if got := fmt.Sprint(ids); got != "[9 10 7 8 5 6 3 4 1 2]" {
		t.Fatal(got)
	}
	var notice Notice
	if _, err := b.Bill(c.ID, day, []Line{{Description: "x", Quantity: 1}, {Description: "y"}}); !errors.As(err, &notice) {
		t.Fatal(err)
	}
	if n, err := b.Invoices.By("").Count(); err != nil || n != 10 {
		t.Fatal("the half done invoice should not have been saved", n, err)
	}
}

func TestMoney(t *testing.T) {
	for in, want := range map[string]int64{"12": 1200, "12,5": 1250, "12.05": 1205, "0": 0, "1200,": 120000} {
		if got, ok := cents(in); !ok || got != want {
			t.Errorf("cents(%q) = %d, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", ",5", "-1", "+1", "1.234,50", "1,234", "x", "1e3", "9999999999999"} {
		if got, ok := cents(in); ok {
			t.Errorf("cents(%q) = %d", in, got)
		}
	}
	for in, want := range map[int64]string{0: "0,00 €", 5: "0,05 €", 123456789: "1.234.567,89 €", -100000: "-1.000,00 €"} {
		if got := euros(in); got != want {
			t.Errorf("euros(%d) = %q", in, got)
		}
	}
}

func TestMakeBackups(t *testing.T) {
	db, err := goisam.Open(filepath.Join(t.TempDir(), "shop.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	folder := t.TempDir()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		makeBackups(ctx, db, folder, 10*time.Millisecond)
	}()
	made := 0
	for limit := time.Now().Add(20 * time.Second); made < 3 && time.Now().Before(limit); time.Sleep(5 * time.Millisecond) {
		names, _ := filepath.Glob(filepath.Join(folder, "shop-*.db.gz"))
		made = len(names)
	}
	stop()
	<-done
	if made < 3 {
		t.Fatalf("it only made %d backups", made)
	}
}

func TestTopClients(t *testing.T) {
	b := newShop(t)
	for i, prices := range [][]int64{{100}, {300, 50}, {}, {200, 10, 5}} {
		c := Client{Name: fmt.Sprint("client ", i+1)}
		if err := b.Clients.Insert(&c); err != nil {
			t.Fatal(err)
		}
		for _, p := range prices {
			if _, err := b.Bill(c.ID, time.Now(), []Line{{Description: "x", Quantity: 1, Price: p}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for n, want := range map[int]string{0: "", 2: "2:2:350 4:3:215 ", 9: "2:2:350 4:3:215 1:1:100 "} {
		top, total, err := b.TopClients(n)
		if err != nil || total != 665 {
			t.Fatal(total, err)
		}
		s := ""
		for _, m := range top {
			s += fmt.Sprintf("%d:%d:%d ", m.Client.ID, m.Invoices, m.Total)
		}
		if s != want {
			t.Errorf("%d: %q, want %q", n, s, want)
		}
	}
}
