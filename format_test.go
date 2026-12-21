package goisam

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The structs that made the files of testdata: see testdata/format.go.
type (
	fmtCity struct {
		Name string `goisam:"name,key"`
		Zone *int64 `goisam:"zone,index:desc"`
	}
	fmtPerson struct {
		ID    int64             `goisam:"id,key,serial"`
		Name  string            `goisam:"name,index:text"`
		City  *string           `goisam:"city,index,ref=cities"`
		Nick  *string           `goisam:"nick,unique"`
		Extra map[string]string `goisam:"extra,json"`
		Photo []byte            `goisam:"photo"`
		Born  time.Time         `goisam:"born,index=born_score:1:desc"`
		Score float64           `goisam:"score,index=born_score:2"`
		OK    bool              `goisam:"ok"`
	}
	fmtKey struct {
		I int64   `goisam:"i,key:1"`
		U uint64  `goisam:"u,key:2:desc"`
		F float64 `goisam:"f,key:3"`
		S string  `goisam:"s,key:4:desc"`
		B []byte  `goisam:"b,key:5"`
		T bool    `goisam:"t,key:6:desc"`
		P int64   `goisam:"p,index,ref=people:cascade"`
	}
)

// TestOldFile opens the file made by version 0.9.0 with its structs, which must
// still match, and goes on working with it. The test with the same name of
// cmd/goisam compares all the data.
func TestOldFile(t *testing.T) {
	data, err := os.ReadFile("testdata/v0.9.0.goisam")
	must(t, err)
	path := filepath.Join(t.TempDir(), "data.db")
	must(t, os.WriteFile(path, data, 0o600))

	// Read-only, the tables cannot be adapted: the structs match as they are.
	db, err := Open(path, &Options{ReadOnly: true})
	must(t, err)
	for _, open := range []func() error{
		func() error { _, err := OpenStore[fmtCity](db, "cities"); return err },
		func() error { _, err := OpenStore[fmtPerson](db, "people"); return err },
		func() error { _, err := OpenStore[fmtKey](db, "keys"); return err },
	} {
		must(t, open())
	}
	must(t, db.Close())

	db, err = Open(path, nil)
	must(t, err)
	defer db.Close()
	if f := db.Stats().Format; f != 3 {
		t.Fatal("format", f)
	}
	if db.Stats().FreelistPages == 0 {
		t.Fatal("the file should have a free list")
	}
	people, err := OpenStore[fmtPerson](db, "people")
	must(t, err)
	keys, err := OpenStore[fmtKey](db, "keys")
	must(t, err)

	old, err := people.Get(2)
	must(t, err)
	if old.Name != "Older" || old.City != nil || !old.Born.IsZero() && old.Born.UnixMicro() != 0 {
		t.Fatalf("%+v", old)
	}
	p, err := people.Get(49) // the one of i = 45
	must(t, err)
	if want := time.Date(1995, 1, 1, 0, 0, 45, 45000, time.UTC); !p.Born.Equal(want) || p.Score != 3.75 ||
		string(p.Photo) != strings.Repeat("\x00photo\xff", 950) {
		t.Fatalf("%+v", p)
	}
	// The text index holds what Fold gave then, and it must still find it.
	for _, name := range []string{"ANGEL", "celik", "núria", "strasse", "日本", "L·L"} {
		if n, err := people.By("name").Eq(name).Count(); err != nil || n == 0 {
			t.Errorf("%q: %d %v", name, n, err)
		}
	}

	// Check compares the indexes with the records, so it notices if what is
	// written now is not like what was there.
	_, err = people.By("").Update(func(p *fmtPerson) { p.Score++; p.Name += "x"; p.Photo = append(p.Photo, 1) })
	must(t, err)
	must(t, db.Check())
	_, err = keys.By("").Update(func(k *fmtKey) { k.P++ })
	must(t, err)
	n := fmtPerson{Name: "New"}
	must(t, people.Insert(&n))
	if n.ID != 64 {
		t.Fatalf("the numbering does not go on: %d", n.ID)
	}
	must(t, people.Delete(14)) // in cascade, the keys that refer to it
	must(t, db.Check())
	must(t, keys.Clear())
	_, err = people.By("").Delete()
	must(t, err)
	must(t, db.Check())
}

// TestErrVersion opens files of other versions of the format. They are not
// damaged, and must not be touched.
func TestErrVersion(t *testing.T) {
	data, err := os.ReadFile("testdata/v0.9.0.goisam")
	must(t, err)
	const pageSize = 512
	setVersion := func(b []byte, page int, v uint32) {
		p := b[page*pageSize : (page+1)*pageSize]
		binary.LittleEndian.PutUint32(p[8:], v)
		fixChecksum(0, p)
	}
	for name, c := range map[string]struct {
		change func(b []byte)
		want   error
		text   string
	}{
		"newer":            {func(b []byte) { setVersion(b, 0, 4); setVersion(b, 1, 4) }, ErrVersion, "newer"},
		"older":            {func(b []byte) { setVersion(b, 0, 2); setVersion(b, 1, 2) }, ErrVersion, "dump"},
		"only page 0":      {func(b []byte) { setVersion(b, 0, 4) }, ErrVersion, "newer"},
		"only page 1":      {func(b []byte) { setVersion(b, 1, 4) }, ErrVersion, "newer"},
		"page 0 damaged":   {func(b []byte) { b[20] ^= 1; setVersion(b, 1, 4) }, ErrVersion, "newer"},
		"version damaged":  {func(b []byte) { b[8] ^= 4; b[pageSize+8] ^= 4 }, ErrCorrupt, "checksum"},
		"one version flip": {func(b []byte) { b[8] ^= 4 }, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "data.db")
			b := append([]byte(nil), data...)
			c.change(b)
			must(t, os.WriteFile(path, b, 0o600))
			check := func(err error) {
				t.Helper()
				if !errors.Is(err, c.want) || c.want != nil && !strings.Contains(err.Error(), c.text) {
					t.Fatal(err)
				}
				if c.want == ErrVersion && errors.Is(err, ErrCorrupt) {
					t.Fatalf("it is not damaged: %v", err)
				}
			}
			for _, o := range []*Options{nil, {ReadOnly: true}} {
				db, err := Open(path, o)
				check(err)
				if err == nil {
					must(t, db.Close())
				}
			}
			check(Restore(path, filepath.Join(dir, "restored.db")))
			if after, err := os.ReadFile(path); err != nil || string(after) != string(b) {
				t.Fatal("the file has changed", err)
			}
		})
	}
}
