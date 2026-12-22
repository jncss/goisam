package goisam

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jncss/goisam/internal/pager"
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

// oldFile makes a copy of the file of format 3 of testdata. The tests of other
// packages, which run at the same time, use that one too, and opening it locks
// it.
func oldFile(t *testing.T) string {
	data, err := os.ReadFile("testdata/v0.9.0.goisam")
	must(t, err)
	path := filepath.Join(t.TempDir(), "old.db")
	must(t, os.WriteFile(path, data, 0o640))
	return path
}

// TestOldFile converts the file made by version 0.9.0, of format 3, opens it
// with its structs, which must still match, and goes on working with it. The
// test with the same name of cmd/goisam compares all the data.
func TestOldFile(t *testing.T) {
	dir := t.TempDir()
	oldPath := oldFile(t)
	data, err := os.ReadFile(oldPath)
	must(t, err)
	for _, o := range []*Options{nil, {ReadOnly: true}, {Shared: true}} {
		_, err := Open(oldPath, o)
		if wantErr(t, err, ErrVersion); !strings.Contains(err.Error(), "upgrade") {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "data.db")
	must(t, Upgrade(oldPath, path))
	wantErr(t, Upgrade(oldPath, path), os.ErrExist)
	if after, err := os.ReadFile(oldPath); err != nil || string(after) != string(data) {
		t.Fatal("the old file has changed", err)
	}
	if st, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o640 {
		t.Fatal("the permissions are those of the old file:", st.Mode(), err)
	}
	must(t, os.Chmod(path, 0o600))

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
	if f := db.Stats().Format; f != 4 {
		t.Fatal("format", f)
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

// TestErrVersion opens files of other versions of the format, or with features
// that this goisam does not know. They are not damaged, and must not be
// touched.
func TestErrVersion(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "current.db")
	must(t, Upgrade(oldFile(t), current))
	data, err := os.ReadFile(current)
	must(t, err)
	const pageSize = 512
	meta := func(b []byte, page int) []byte { return b[page*pageSize : (page+1)*pageSize] }
	setVersion := func(b []byte, page int, v uint32) {
		binary.LittleEndian.PutUint32(meta(b, page)[8:], v)
		fixChecksum(pager.PageID(page), meta(b, page))
	}
	setFeature := func(b []byte, at int, bit uint64) {
		for page := range 2 {
			binary.LittleEndian.PutUint64(meta(b, page)[at:], bit)
			fixChecksum(pager.PageID(page), meta(b, page))
		}
	}
	const compat, roCompat, incompat = 76, 84, 92
	for name, c := range map[string]struct {
		change   func(b []byte)
		want     error
		text     string
		readOnly bool // ReadOnly opens it
	}{
		"newer":            {func(b []byte) { setVersion(b, 0, 5); setVersion(b, 1, 5) }, ErrVersion, "newer", false},
		"older":            {func(b []byte) { setVersion(b, 0, 2); setVersion(b, 1, 2) }, ErrVersion, "dump", false},
		"only page 0":      {func(b []byte) { setVersion(b, 0, 5) }, ErrVersion, "newer", false},
		"only page 1":      {func(b []byte) { setVersion(b, 1, 5) }, ErrVersion, "newer", false},
		"page 0 damaged":   {func(b []byte) { b[20] ^= 1; setVersion(b, 1, 5) }, ErrVersion, "newer", false},
		"version damaged":  {func(b []byte) { b[8] ^= 4; b[pageSize+8] ^= 4 }, ErrCorrupt, "checksum", false},
		"one version flip": {func(b []byte) { b[8] ^= 4 }, nil, "", true},
		"features damaged": {func(b []byte) { b[incompat] ^= 1; b[pageSize+incompat] ^= 1 }, ErrCorrupt, "features", false},
		"incompat":         {func(b []byte) { setFeature(b, incompat, 1<<40) }, ErrVersion, "0x10000000000", false},
		"roCompat":         {func(b []byte) { setFeature(b, roCompat, 1<<41) }, ErrVersion, "ReadOnly", true},
		"compat":           {func(b []byte) { setFeature(b, compat, 1<<42) }, nil, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "data.db")
			b := append([]byte(nil), data...)
			c.change(b)
			must(t, os.WriteFile(path, b, 0o600))
			check := func(err error, want error) {
				t.Helper()
				if !errors.Is(err, want) || want != nil && !strings.Contains(err.Error(), c.text) {
					t.Fatal(err)
				}
				if want == ErrVersion && errors.Is(err, ErrCorrupt) {
					t.Fatalf("it is not damaged: %v", err)
				}
			}
			for _, o := range []*Options{nil, {ReadOnly: true}} {
				want := c.want
				if o != nil && c.readOnly {
					want = nil
				}
				db, err := Open(path, o)
				check(err, want)
				if err == nil {
					must(t, db.Close())
				}
			}
			if c.want != nil {
				check(Restore(path, filepath.Join(dir, "restored.db")), c.want)
				if after, err := os.ReadFile(path); err != nil || string(after) != string(b) {
					t.Fatal("the file has changed", err)
				}
			}
		})
	}
}

// A feature of compat that this goisam does not know stays when it writes.
func TestUnknownCompatStays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	must(t, Upgrade(oldFile(t), path))
	b, err := os.ReadFile(path)
	must(t, err)
	for page := range 2 {
		m := b[page*512 : (page+1)*512]
		binary.LittleEndian.PutUint64(m[76:], 1<<42)
		binary.LittleEndian.PutUint64(m[100:], 7) // the version of the application
		fixChecksum(pager.PageID(page), m)
	}
	must(t, os.WriteFile(path, b, 0o600))
	db, err := Open(path, nil)
	must(t, err)
	for range 3 { // in both meta pages
		must(t, db.Update(func(tx *Tx) error { return tx.DropTable("keys") }))
		_, err := OpenStore[fmtKey](db, "keys")
		must(t, err)
	}
	must(t, db.Close())
	b, err = os.ReadFile(path)
	must(t, err)
	for page := range 2 {
		m := b[page*512 : (page+1)*512]
		if f, v := binary.LittleEndian.Uint64(m[76:]), binary.LittleEndian.Uint64(m[100:]); f != 1<<42 || v != 7 {
			t.Fatalf("page %d: compat %#x, version of the application %d", page, f, v)
		}
	}
}
