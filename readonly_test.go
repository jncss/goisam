package goisam

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "r.db")
	_, err := Open(path, &Options{ReadOnly: true})
	wantErr(t, err, os.ErrNotExist) // it is not created
	db, err := Open(path, nil)
	must(t, err)
	clients := store[client](t, db, "clients")
	anna := client{Name: "Anna"}
	must(t, clients.Insert(&anna))
	must(t, db.Close())
	must(t, os.Chmod(path, 0o400)) // so that nothing can write to it
	t.Cleanup(func() { os.Chmod(path, 0o600) })
	before, err := os.ReadFile(path)
	must(t, err)

	db, err = Open(path, &Options{ReadOnly: true})
	must(t, err)
	_, err = Open(path, &Options{ReadOnly: true})
	wantErr(t, err, ErrLocked) // without Shared it is still exclusive
	clients, err = OpenStore[client](db, "clients")
	must(t, err)
	if c, err := clients.Get(anna.ID); err != nil || c.Name != "Anna" {
		t.Fatal(c, err)
	}
	if n, err := clients.By("").Count(); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	wantErr(t, clients.Insert(&client{Name: "Biel"}), ErrReadOnly)
	wantErr(t, clients.Modify(func(c *client) { c.Name = "x" }, anna.ID), ErrReadOnly)
	wantErr(t, db.Update(func(*Tx) error { return nil }), ErrReadOnly)
	_, err = OpenStore[client](db, "others")
	wantErr(t, err, ErrSchema)
	wantErr(t, err, ErrReadOnly)
	_, err = OpenStore[struct {
		ID    int64  `goisam:"id,key,serial"`
		Extra string `goisam:"extra"`
	}](db, "clients")
	wantErr(t, err, ErrSchema)
	type all struct {
		Tables[all]
		Clients *Store[client] `goisam:"clients"`
	}
	a, err := OpenAll[all](db)
	must(t, err)
	wantErr(t, a.Update(func(*all) error { return nil }), ErrReadOnly)
	must(t, a.View(func(a *all) error { _, err := a.Clients.Get(anna.ID); return err }))
	must(t, db.Check())
	must(t, db.CopyTo(filepath.Join(dir, "copy.db")))
	_, err = db.Backup(dir, nil)
	must(t, err)
	must(t, db.Close())

	after, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("the file has changed")
	}
}

func TestReadOnlyShared(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	w, err := Open(path, &Options{Shared: true})
	if errors.Is(err, ErrNoShared) {
		t.Skip(err)
	}
	must(t, err)
	defer w.Close()
	ws := store[client](t, w, "clients")
	var rs [2]*Store[client]
	for i := range rs {
		r, err := Open(path, &Options{Shared: true, ReadOnly: true})
		must(t, err)
		defer r.Close()
		rs[i] = store[client](t, r, "clients")
	}
	for i := range 20 {
		c := client{Name: "x"}
		must(t, ws.Insert(&c))
		for _, r := range rs {
			if n, err := r.By("").Count(); err != nil || n != i+1 {
				t.Fatal(n, err)
			}
		}
		// A long reader keeps its snapshot while the writer goes on.
		if i == 10 {
			err := rs[0].db.View(func(tx *Tx) error {
				for range 30 {
					must(t, ws.Modify(func(c *client) { c.Name += "y" }, c.ID))
				}
				got, err := rs[0].With(tx).Get(c.ID)
				if err == nil && got.Name != "x" {
					err = errors.New("the snapshot has changed: " + got.Name)
				}
				return err
			})
			must(t, err)
		}
	}
	wantErr(t, rs[1].Insert(&client{}), ErrReadOnly)
	must(t, w.Check())
}
