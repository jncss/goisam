package main

import (
	"bytes"
	"context"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jncss/goisam"
)

type sgClient struct {
	ID    int64             `goisam:"id,key,serial"`
	Name  string            `goisam:"name,index:text"`
	City  *string           `goisam:"city,index=city_since:1"`
	TaxID *string           `goisam:"tax_id,unique"`
	Since time.Time         `goisam:"since,index=city_since:2:desc"`
	Extra map[string]string `goisam:"extra,json"`
	Photo []byte            `goisam:"photo"`
	VIP   bool              `goisam:"vip"`
}

type sgInvoice struct {
	Total  int64     `goisam:"total"`
	Date   time.Time `goisam:"date,index=client_date:2"`
	ID     int64     `goisam:"id,key,serial"`
	Client int64     `goisam:"client,ref=clients,index=client_date:1"`
	Rate   float32   `goisam:"rate"`
}

type sgLine struct {
	N       uint16  `goisam:"n,key:2:desc"`
	Invoice int64   `goisam:"invoice,key:1,ref=invoices:cascade"`
	Product string  `goisam:"product,index"`
	Boss    *int64  `goisam:"boss,index,ref=clients"`
	Price   float64 `goisam:"price"`
}

type sgEmpty struct {
	Key   string `goisam:"key,key"`
	Count int64  `goisam:"count"`
}

// sgFile makes a file with tables of every kind.
func sgFile(t *testing.T) string {
	path := filepath.Join(t.TempDir(), "shop.db")
	db, err := goisam.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	clients, err := goisam.OpenStore[sgClient](db, "clients")
	if err != nil {
		t.Fatal(err)
	}
	invoices, err := goisam.OpenStore[sgInvoice](db, "invoices")
	if err != nil {
		t.Fatal(err)
	}
	lines, err := goisam.OpenStore[sgLine](db, "lines")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := goisam.OpenStore[sgEmpty](db, "empty_things"); err != nil {
		t.Fatal(err)
	}
	// A table made without a struct, with the indexes in another order than the
	// fields, an index that begins with the second field of the key, and a field
	// added later with a default value.
	must(t, db.Update(func(tx *goisam.Tx) error {
		_, err := tx.CreateTable(goisam.Def{
			Name:   "free",
			Fields: []goisam.Field{{Name: "a", Kind: goisam.Int64}, {Name: "b", Kind: goisam.String}, {Name: "c", Kind: goisam.Int64}},
			Key:    []goisam.KeyField{{Name: "b"}, {Name: "a", Desc: true}},
			Indexes: []goisam.Index{
				{Name: "by_c_a", Fields: []goisam.KeyField{{Name: "c", Desc: true}, {Name: "a"}}},
				{Name: "a", Fields: []goisam.KeyField{{Name: "a"}}, Unique: true},
			},
		})
		if err != nil {
			return err
		}
		tb, err := tx.Table("free")
		if err != nil {
			return err
		}
		if err := tb.Insert(int64(1), "x", int64(2)); err != nil {
			return err
		}
		return tb.AddField(goisam.Field{Name: "d", Kind: goisam.String, Default: "new"})
	}))
	vic, tax := "Vic", "B123"
	since := time.Date(2020, 5, 1, 0, 0, 0, 0, time.UTC)
	must(t, clients.Insert(
		&sgClient{Name: "Anna", City: &vic, TaxID: &tax, Since: since, Extra: map[string]string{"a": "b"}},
		&sgClient{Name: "Pere"}, // zero time and nil map
	))
	must(t, invoices.Insert(&sgInvoice{Client: 1, Date: since, Total: 100}, &sgInvoice{Client: 1, Date: since.AddDate(0, 1, 0), Total: 50}))
	one := int64(2)
	must(t, lines.Insert(&sgLine{Invoice: 1, N: 1, Product: "pa", Boss: &one}, &sgLine{Invoice: 1, N: 2, Product: "vi"}))
	return path
}

func TestStruct(t *testing.T) {
	path := sgFile(t)
	code, errOut, status := runTool(t, "struct", "-typed", path)
	if status != 0 {
		t.Fatal(errOut)
	}
	for _, want := range []string{
		"package main",
		"type Client struct {",
		"\tID    int64           `goisam:\"id,key,serial\"`",
		"`goisam:\"name,index:text\"`",
		"City  *string         `goisam:\"city,index=city_since\"`",
		"TaxID *string         `goisam:\"tax_id,unique\"`",
		"Since time.Time       `goisam:\"since,index=city_since:desc\"`\n",
		"Extra json.RawMessage `goisam:\"extra,json\"` // all its values are JSON: put the real type",
		"`goisam:\"date,index=client_date:2\"`\n",
		"`goisam:\"client,index=client_date:1,ref=clients\"`",
		"`goisam:\"n,key:2:desc\"`",
		"`goisam:\"invoice,key:1,ref=invoices:cascade\"`",
		"Boss    *int64  `goisam:\"boss,index,ref=clients\"`",
		"\tCount int64  `goisam:\"count\"`",
		"type EmptyThing struct {",
		"type Shop struct {\n\tgoisam.Tables[Shop]",
		"EmptyThings *goisam.Store[EmptyThing] `goisam:\"empty_things\"`",
		"func (d *Shop) Client(id int64) (Client, error) { return d.Clients.Get(id) }",
		"func (d *Shop) Line(invoice int64, n uint64) (Line, error)",
		"func (d *Shop) LinesByInvoice(invoice int64) goisam.Query[Line] { return d.Lines.By(\"\").Eq(invoice) }",
		"func (d *Shop) ClientsByCitySince(city string, since time.Time) goisam.Query[Client]",
		"func (d *Shop) InvoiceClient(r *Invoice) (Client, error) { return d.Clients.Get(r.Client) }",
		"func (d *Shop) ClientInvoices(client int64) goisam.Query[Invoice] {\n\treturn d.Invoices.By(\"client_date\").Eq(client)",
		"func (d *Shop) LineBoss(r *Line) (Client, error) {\n\tif r.Boss == nil {",
		"func (d *Shop) ClientLines(boss int64) goisam.Query[Line]",
		"func (d *Shop) InvoiceLines(invoice int64) goisam.Query[Line] { return d.Lines.By(\"\").Eq(invoice) }",
		"IndexClientsCitySince = \"city_since\"",
		"TableEmptyThings      = \"empty_things\"",
		"\tA int64  `goisam:\"a,key:2:desc,index=by_c_a:2,unique\"`",
		"\tB string `goisam:\"b,key:1\"`",
		"\tC int64  `goisam:\"c,index=by_c_a:1:desc\"`",
		"\tD string `goisam:\"d\"`",
		"func (d *Shop) GetFree(b string, a int64) (Free, error) { return d.Free.Get(b, a) }",
		"func (d *Shop) FreeByB(b string) goisam.Query[Free] { return d.Free.By(\"\").Eq(b) }",
	} {
		if !strings.Contains(spaces(code), spaces(want)) {
			t.Errorf("missing %q in:\n%s", want, code)
		}
	}

	// The code compiles, and the structs open the file read-only: if any tag were
	// different, OpenAll would have to change the tables, and could not.
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "shop.go"), []byte(code), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(`package main

import (
	"fmt"
	"os"

	"github.com/jncss/goisam"
)

func main() {
	db, err := goisam.Open(os.Args[1], &goisam.Options{ReadOnly: true})
	if err != nil {
		panic(err)
	}
	shop, err := goisam.OpenAll[Shop](db)
	if err != nil {
		panic(err)
	}
	anna, err := shop.Client(1)
	fmt.Println(anna.Name, *anna.City, anna.Since.Year(), string(anna.Extra), err)
	n, err := shop.ClientInvoices(1).Count()
	fmt.Println(n, err)
	lines, err := shop.InvoiceLines(1).Slice()
	fmt.Println(len(lines), lines[0].N, err)
	boss, err := shop.LineBoss(&lines[1])
	fmt.Println(boss.Name, err)
	_, err = shop.LineBoss(&lines[0])
	fmt.Println(err)
	ok, err := shop.ClientExists(3)
	fmt.Println(ok, err)
	free, err := shop.GetFree("x", 1)
	fmt.Println(free.C, free.D, err)
	err = shop.DeleteClient(2)
	fmt.Println(err)
}
`), 0o600))
	cmd := osexec.Command("go", "run", filepath.Join(dir, "main.go"), filepath.Join(dir, "shop.go"), path)
	cmd.Dir = "../.." // so that it finds the module
	out, err := cmd.CombinedOutput()
	want := `Anna Vic 2020 {"a":"b"} <nil>
2 <nil>
2 2 <nil>
Pere <nil>
goisam: the record does not exist
false <nil>
2 new <nil>
goisam: read-only transaction: the file is open with ReadOnly
`
	if err != nil || string(out) != want {
		t.Fatalf("%v\n%s\nwant:\n%s", err, out, want)
	}
}

// In the files from before Field.Time, the dates are guessed.
func TestStructGuessesDates(t *testing.T) {
	path := sgFile(t)
	db, err := goisam.Open(path, nil)
	must(t, err)
	must(t, db.Update(func(tx *goisam.Tx) error {
		c, err := tx.Table("clients")
		if err != nil {
			return err
		}
		return c.SetTime("since", false)
	}))
	must(t, db.Close())
	code, errOut, status := runTool(t, "struct", path)
	if status != 0 {
		t.Fatal(errOut)
	}
	want := "Since time.Time `goisam:\"since,index=city_since:desc\"` // all its values look like dates"
	if !strings.Contains(spaces(code), spaces(want)) {
		t.Errorf("missing %q in:\n%s", want, code)
	}
}

func TestStructOptions(t *testing.T) {
	path := sgFile(t)
	code, errOut, status := runTool(t, "struct", "-package", "data", "-name", "Data", path, "clients", "lines")
	if status != 0 {
		t.Fatal(errOut)
	}
	for _, want := range []string{"package data\n", "type Data struct {", "type Client struct", "type Line struct"} {
		if !strings.Contains(code, want) {
			t.Errorf("missing %q in:\n%s", want, code)
		}
	}
	for _, not := range []string{"type Invoice struct", "func (d *Data)"} {
		if strings.Contains(code, not) {
			t.Errorf("%q should not be in:\n%s", not, code)
		}
	}
	for _, args := range [][]string{
		{"struct", path, "nothing"},
		{"struct", "-name", "data", path},
		{"struct", "-package", "a b", path},
		{"struct"},
	} {
		if _, _, status := runTool(t, args...); status == 0 {
			t.Errorf("%v should fail", args)
		}
	}
}

func TestGoNames(t *testing.T) {
	for in, want := range map[string]string{
		"tax_id": "TaxID", "clients": "Clients", "url": "URL", "2nd": "X2nd", "city-name": "CityName",
		"àger": "Àger", "already_OK": "AlreadyOK",
	} {
		if got := goName(in); got != want {
			t.Errorf("goName(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"clients": "client", "cities": "city", "boxes": "box", "address": "address", "bus": "bus", "data": "data",
	} {
		if got := singular(in); got != want {
			t.Errorf("singular(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"TaxID": "taxID", "ID": "id", "URLPath": "urlPath", "Type": "type_"} {
		if got := lowerName(in); got != want {
			t.Errorf("lowerName(%q) = %q, want %q", in, got, want)
		}
	}
}

// runTool runs the command as main does, and returns what it writes.
func runTool(t *testing.T, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errOut bytes.Buffer
	status = run(context.Background(), args, strings.NewReader(""), &out, &errOut)
	return out.String(), errOut.String(), status
}

// spaces leaves a single space where there are several, as gofmt aligns.
func spaces(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '\t' }), " ")
}
