package goisam

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type (
	meClient struct {
		ID   int64  `goisam:"id,key,serial"`
		Name string `goisam:"name"`
	}
	// meClient2 is meClient some time later.
	meClient2 struct {
		ID   int64  `goisam:"id,key,serial"`
		Name string `goisam:"name,index"`
		City string `goisam:"city"`
	}
	meOrder struct {
		ID     int64 `goisam:"id,key,serial"`
		Client int64 `goisam:"client,index,ref=clients"`
	}
	meOne struct {
		Clients *Store[meClient] `goisam:"clients"`
	}
	meTwo struct {
		Clients *Store[meClient2] `goisam:"clients"`
		Orders  *Store[meOrder]   `goisam:"orders"`
	}
	meRenamed struct {
		People *Store[meClient] `goisam:"people,was=clients"`
	}
)

// With MustExist, a missing table is an error and nothing is changed.
func TestMustExistTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	db, err := Open(path, nil)
	must(t, err)
	one, err := OpenAll[meOne](db)
	must(t, err)
	must(t, one.Clients.Insert(&meClient{Name: "Anna"}))
	before := dumpText(t, db)
	must(t, db.Close())

	for _, o := range []*Options{
		{MustExist: true},
		{MustExist: true, Shared: true},
		{MustExist: true, ReadOnly: true},
	} {
		db, err := Open(path, o)
		must(t, err)
		_, err = OpenStore[meOrder](db, "orders")
		if wantErr(t, err, ErrNoTable); !strings.Contains(err.Error(), `"orders"`) {
			t.Errorf("it does not tell the table: %v", err)
		}
		_, err = OpenAll[meTwo](db) // clients would have to change too, but does not
		wantErr(t, err, ErrNoTable)
		if got := dumpText(t, db); got != before {
			t.Errorf("%+v: something has changed:\n%s", o, got)
		}
		one, err := OpenAll[meOne](db) // the ones that are there open
		must(t, err)
		if c, err := one.Clients.Get(1); err != nil || c.Name != "Anna" {
			t.Errorf("%+v, %v", c, err)
		}
		must(t, db.Close())
	}

	// All the missing ones are in the error.
	db, err = Open(path, &Options{MustExist: true})
	must(t, err)
	_, err = OpenAll[struct {
		Orders  *Store[meOrder]  `goisam:"orders"`
		Clients *Store[meClient] `goisam:"clients"`
		Old     *Store[meClient] `goisam:"old,was=older"`
	}](db)
	if wantErr(t, err, ErrNoTable); !strings.Contains(err.Error(), `"orders", "old"`) {
		t.Error(err)
	}
	must(t, db.Close())

	// The tables that exist are adapted and renamed, and the ones asked for
	// explicitly are created.
	db, err = Open(path, &Options{MustExist: true})
	must(t, err)
	defer db.Close()
	_, err = OpenStore[meClient2](db, "clients")
	must(t, err)
	_, err = OpenAll[meRenamed](db)
	must(t, err)
	must(t, db.Update(func(tx *Tx) error {
		_, err := tx.CreateTable(Def{Name: "clients", Fields: []Field{{Name: "id", Kind: Int64}}, Key: []KeyField{{Name: "id"}}})
		return err
	}))
	_, err = db.Load(strings.NewReader(strings.ReplaceAll(before, `"clients"`, `"others"`)))
	must(t, err)
	must(t, db.View(func(tx *Tx) error {
		names, err := tx.Tables()
		if slices.Sort(names); !slices.Equal(names, []string{"clients", "others", "people"}) {
			t.Error(names)
		}
		return err
	}))
	must(t, db.Check())
}

func dumpText(t *testing.T, db *DB) string {
	t.Helper()
	var b strings.Builder
	must(t, db.Dump(&b))
	return b.String()
}
