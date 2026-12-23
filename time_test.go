package goisam

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type (
	timeRow struct {
		ID   int64      `goisam:"id,key,serial"`
		At   time.Time  `goisam:"at,index"`
		End  *time.Time `goisam:"end"`
		N    int64      `goisam:"n"`
		JSON time.Time  `goisam:"json,json"`
	}
	timeMore struct {
		timeRow
		Added time.Time `goisam:"added"`
	}
	timeInt struct { // like timeRow, but at is a number
		ID   int64      `goisam:"id,key,serial"`
		At   int64      `goisam:"at,index"`
		End  *time.Time `goisam:"end"`
		N    int64      `goisam:"n"`
		JSON time.Time  `goisam:"json,json"`
	}
)

// timesOf returns the fields of table rows that have Time.
func timesOf(t *testing.T, db *DB) string {
	t.Helper()
	var names []string
	must(t, db.View(func(tx *Tx) error {
		tb, err := tx.Table("rows")
		if err != nil {
			return err
		}
		d, err := tb.Def()
		for _, f := range d.Fields {
			if f.Time {
				names = append(names, f.Name)
			}
		}
		return err
	}))
	return strings.Join(names, " ")
}

// unmark leaves the table as a goisam from before Field.Time would.
func unmark(t *testing.T, db *DB) {
	t.Helper()
	must(t, db.Update(func(tx *Tx) error {
		tb, err := tx.Table("rows")
		if err != nil {
			return err
		}
		for _, f := range tb.Columns() {
			if err := tb.SetTime(f, false); err != nil {
				return err
			}
		}
		return nil
	}))
}

func TestTimeMark(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.db")
	db, err := Open(path, nil)
	must(t, err)
	defer func() { db.Close() }()
	rows, err := OpenStore[timeRow](db, "rows")
	must(t, err)
	day := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	must(t, rows.Insert(&timeRow{At: day, N: 7}))
	wantTimes := func(want string) {
		t.Helper()
		if got := timesOf(t, db); got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	reopen := func(o *Options) {
		t.Helper()
		must(t, db.Close())
		db, err = Open(path, o)
		must(t, err)
	}
	wantTimes("at end")
	reopen(nil)
	wantTimes("at end")

	// A copy, a dump and a new field keep it.
	must(t, db.CopyTo(filepath.Join(dir, "copy.db")))
	if s := dumpOf(t, filepath.Join(dir, "copy.db")); strings.Count(s, `"time":true`) != 2 {
		t.Fatal(s)
	}

	// Without it, as in an older file: ReadOnly opens it all the same and does not
	// change anything, and otherwise it is set.
	unmark(t, db)
	old := dumpOf2(t, db)
	if strings.Contains(old, `"time"`) {
		t.Fatal(old)
	}
	reopen(&Options{ReadOnly: true})
	if rows, err = OpenStore[timeRow](db, "rows"); err != nil {
		t.Fatal(err)
	}
	if r, err := rows.Get(1); err != nil || !r.At.Equal(day) {
		t.Fatal(r, err)
	}
	wantTimes("")
	reopen(nil)
	rows, err = OpenStore[timeRow](db, "rows")
	must(t, err)
	wantTimes("at end")
	if r, err := rows.Get(1); err != nil || !r.At.Equal(day) || r.N != 7 {
		t.Fatal(r, err)
	}

	// Opening again with the same struct writes nothing.
	before := db.Stats().TxID
	_, err = OpenStore[timeRow](db, "rows")
	must(t, err)
	if after := db.Stats().TxID; after != before {
		t.Fatal("it has written", before, after)
	}

	// The struct rules, also over the fields that it adds.
	_, err = OpenStore[timeMore](db, "rows")
	must(t, err)
	wantTimes("at end added")
	_, err = OpenStore[timeInt](db, "rows") // it does not know added
	must(t, err)
	wantTimes("end added")
	must(t, db.Check())
}

// dumpOf2 is dumpOf with the database already open.
func dumpOf2(t *testing.T, db *DB) string {
	t.Helper()
	var b strings.Builder
	must(t, db.Dump(&b))
	return b.String()
}

// A dump with the dates marked and one without them can be added to a table
// that is the other way round, and what is known is not lost.
func TestLoadTimeMark(t *testing.T) {
	newDB := func() *DB {
		db, err := OpenMemory(nil)
		must(t, err)
		t.Cleanup(func() { db.Close() })
		_, err = OpenStore[timeRow](db, "rows")
		must(t, err)
		return db
	}
	marked := newDB()
	rows, err := OpenStore[timeRow](marked, "rows")
	must(t, err)
	must(t, rows.Insert(&timeRow{ID: 5, N: 1}))
	with := dumpOf2(t, marked)
	unmark(t, marked)
	without := dumpOf2(t, marked)

	for _, c := range []struct {
		name, dump string
		unmark     bool
		want       string
	}{
		{"both", with, false, "at end"},
		{"only the table", without, false, "at end"},
		{"only the dump", with, true, "at end"},
		{"none", without, true, ""},
	} {
		db := newDB()
		if c.unmark {
			unmark(t, db)
		}
		if _, err := db.Load(strings.NewReader(c.dump)); err != nil {
			t.Fatal(c.name, err)
		}
		if got := timesOf(t, db); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		empty, err := OpenMemory(nil)
		must(t, err)
		defer empty.Close()
		_, err = empty.Load(strings.NewReader(c.dump))
		must(t, err)
		if got := timesOf(t, empty); (got != "") != (c.dump == with) {
			t.Errorf("%s: %q in a new one", c.name, got)
		}
	}
}
