package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jncss/goisam"
)

func TestRecover(t *testing.T) {
	type client struct {
		ID   int64  `goisam:"id,key,serial"`
		Name string `goisam:"name,index"`
	}
	type invoice struct {
		ID     int64  `goisam:"id,key,serial"`
		Client int64  `goisam:"client,index,ref=clients"`
		Text   string `goisam:"text"`
	}
	dir := t.TempDir()
	path, to := filepath.Join(dir, "data.db"), filepath.Join(dir, "new.db")
	db, err := goisam.Open(path, &goisam.Options{PageSize: 512})
	must(t, err)
	clients, err := goisam.OpenStore[client](db, "clients")
	must(t, err)
	invoices, err := goisam.OpenStore[invoice](db, "invoices")
	must(t, err)
	mark := "only in the record of client 7 " + strings.Repeat("z", 2000)
	for i := 1; i <= 10; i++ {
		c := client{Name: "client"}
		must(t, clients.Insert(&c))
	}
	must(t, invoices.Insert(&invoice{Client: 7, Text: "a"}, &invoice{Client: 8, Text: mark}, &invoice{Client: 9, Text: "c"}))
	must(t, db.Close())

	code, out, errOut := exec("recover", path, to)
	if code != 0 || !strings.Contains(out, "clients: 10 records saved\ninvoices: 3 records saved\nok: ") {
		t.Fatal(code, out, errOut)
	}
	if dumpOf(t, to) != dumpOf(t, path) {
		t.Fatal("it is not the same")
	}
	if code, _, errOut := exec("recover", path, to); code != 1 || !strings.Contains(errOut, "already exists") {
		t.Fatal(code, errOut)
	}

	b, err := os.ReadFile(path)
	must(t, err)
	b[strings.LastIndex(string(b), strings.Repeat("z", 100))] = '!'
	must(t, os.WriteFile(path, b, 0o600))
	must(t, os.Remove(to))
	if code, _, _ := exec("check", path); code == 0 {
		t.Fatal("it should be damaged")
	}
	code, out, errOut = exec("recover", path, to)
	if code != 0 || !strings.Contains(out, "invoices: 2 records saved\n  1 record is missing:\n    id=2\n1 page cannot be read: ") ||
		!strings.Contains(out, "\nincomplete: ") {
		t.Fatal(code, out, errOut)
	}
	if code, _, errOut := exec("check", to); code != 0 {
		t.Fatal(errOut)
	}
	noFile(t, to+".x")
	if after, err := os.ReadFile(path); err != nil || string(after) != string(b) {
		t.Fatal("the original has changed", err)
	}

	// The two meta pages: there is nothing to start from.
	bad := filepath.Join(dir, "bad.db")
	c := append([]byte(nil), b...)
	clear(c[:1024])
	must(t, os.WriteFile(bad, c, 0o600))
	other := filepath.Join(dir, "other.db")
	if code, _, errOut := exec("recover", bad, other); code != 1 || !strings.Contains(errOut, "no valid meta page") {
		t.Fatal(code, errOut)
	}
	noFile(t, other)
	if code, _, errOut := exec("recover", "../../testdata/v0.9.0.goisam.gz", other); code != 1 || !strings.Contains(errOut, "goisam restore") {
		t.Fatal(code, errOut)
	}
	noFile(t, other)
}
