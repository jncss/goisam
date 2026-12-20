package table

import (
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/jncss/goisam/internal/keyenc"
)

// checkCache checks that what the Cache gives is the same as parsing the
// catalog again.
func checkCache(t testing.TB, tx *Tx) {
	t.Helper()
	names, err := tx.Tables()
	must(t, err)
	for _, name := range names {
		b, _, err := tx.cat.Get([]byte(name))
		must(t, err)
		got := tx.cache.get(name, b)
		if got == nil {
			t.Fatalf("%q is not in the cache", name)
		}
		m, err := unmarshalMeta(b)
		must(t, err)
		want, err := newSchema(m)
		must(t, err)
		// The old decoders depend on what has been read.
		g := *got
		g.decoders, want.decoders = nil, nil
		if !reflect.DeepEqual(&g, want) {
			t.Fatalf("%q: the cache has\n%+v\nand the catalog\n%+v", name, g, *want)
		}
	}
}

// A hit must give the very same definition, also right after writing.
func TestCacheIsUsed(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, _ := clientsTable(t, p)
	must(t, tx.Commit())
	for i := range 5 {
		tx := begin(t, p)
		tb := open(t, tx, "clients")
		must(t, tb.Insert(100+i, fmt.Sprint("name", i), "Vic", nil))
		must(t, tx.Commit())
		if a, b := open(t, beginRead(t, p), "clients"), open(t, beginRead(t, p), "clients"); a.schema != b.schema || a.schema != tb.schema {
			t.Fatal("the definition has been parsed again")
		}
	}
	tx2, err := BeginRead(p, nil) // without a Cache it also works
	must(t, err)
	defer tx2.Rollback()
	if _, err := open(t, tx2, "clients").Get(100); err != nil {
		t.Fatal(err)
	}
}

// Each transaction must see its own definition, whatever the others do.
func TestCacheAndSnapshots(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, _ := clientsTable(t, p)
	must(t, tx.Commit())
	columns := func(tx *Tx, want int) {
		t.Helper()
		tb := open(t, tx, "clients")
		row, err := tb.Get(1)
		must(t, err)
		if len(tb.Columns()) != want || len(row) != want {
			t.Fatalf("%v %v: expected %d fields", tb.Columns(), row, want)
		}
	}
	n := len(open(t, beginRead(t, p), "clients").Columns())
	old := beginRead(t, p) // it has not opened the table yet
	extra := Field{Name: "extra", Kind: keyenc.Bytes, Default: []byte("abc")}

	tx = begin(t, p) // undone
	must(t, open(t, tx, "clients").AddField(extra))
	columns(tx, n+1)
	must(t, tx.Rollback())
	columns(beginRead(t, p), n)

	tx = begin(t, p)
	must(t, open(t, tx, "clients").AddField(extra))
	columns(beginRead(t, p), n) // while it has not been committed
	must(t, tx.Commit())
	columns(beginRead(t, p), n+1)
	columns(old, n)
	columns(beginRead(t, p), n+1)

	// The default value and the list of fields do not let the shared ones be
	// changed.
	tb := open(t, beginRead(t, p), "clients")
	row, err := tb.Get(1)
	must(t, err)
	copy(row[n].([]byte), "XXX")
	_ = append(tb.Columns(), "another")
	row, err = open(t, beginRead(t, p), "clients").Get(1)
	must(t, err)
	if string(row[n].([]byte)) != "abc" {
		t.Fatalf("%q", row[n])
	}

	// A table dropped and created with the same name has nothing to do with it.
	tx = begin(t, p)
	must(t, tx.DropTable("clients"))
	_, err = tx.CreateTable(Def{Name: "clients", Fields: []Field{{Name: "a", Kind: keyenc.Int64}}, Key: []KeyField{{Name: "a"}}})
	must(t, err)
	must(t, open(t, tx, "clients").Insert(1))
	must(t, tx.Commit())
	columns(beginRead(t, p), 1)
	columns(old, n)
	checkFile(t, p)
}

// With -race: many readers share a definition, with records of old versions,
// while somebody changes it.
func TestCacheConcurrent(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, _ := clientsTable(t, p)
	must(t, tx.Commit())
	var wg sync.WaitGroup
	done := make(chan struct{})
	stop := sync.OnceFunc(func() { close(done); wg.Wait() })
	defer stop()
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				tx, err := BeginRead(p, cacheOf(p))
				if err != nil {
					t.Error(err)
					return
				}
				tb, err := tx.Table("clients")
				if err == nil {
					var row []any
					if row, err = tb.Get(1); err == nil && len(row) != len(tb.Columns()) {
						err = fmt.Errorf("%v has the fields %v", row, tb.Columns())
					}
				}
				tx.Rollback()
				if err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for i := range 100 {
		tx := begin(t, p)
		tb := open(t, tx, "clients")
		must(t, tb.AddField(Field{Name: fmt.Sprint("f", i), Kind: keyenc.Int64, Nullable: true, Default: i}))
		must(t, tb.Upsert(append([]any{50, "x", "y", nil}, make([]any, len(tb.Columns())-4)...)...))
		if i%2 == 0 {
			must(t, tx.Commit())
		} else {
			must(t, tx.Rollback())
		}
	}
	stop()
	checkFile(t, p)
}

func TestCacheLimit(t *testing.T) {
	var c Cache
	for i := range 3 * maxCached {
		c.put([]byte("x"), &schema{meta: tableMeta{Name: fmt.Sprint(i)}})
		if len(c.entries) > maxCached || c.get(fmt.Sprint(i), []byte("x")) == nil || c.get(fmt.Sprint(i), []byte("y")) != nil {
			t.Fatal(i, len(c.entries))
		}
	}
}
