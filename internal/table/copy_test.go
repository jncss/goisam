package table

import (
	"testing"

	"github.com/jncss/goisam/internal/keyenc"
	"github.com/jncss/goisam/internal/pager"
)

func TestCopyInBatches(t *testing.T) {
	defer func(n int) { copyBatch = n }(copyBatch)
	copyBatch = 5000

	src, _ := newPager(t, 512)
	tx := begin(t, src)
	for _, name := range []string{"a", "b", "empty"} {
		tb, err := tx.CreateTable(Def{
			Name:    name,
			Fields:  []Field{{Name: "id", Kind: keyenc.Int64, Serial: true}, {Name: "x", Kind: keyenc.Bytes}, {Name: "n", Kind: keyenc.Int64}},
			Key:     []KeyField{{Name: "id"}},
			Indexes: []Index{{Name: "n", Fields: []KeyField{{Name: "n", Desc: true}}}},
		})
		must(t, err)
		for i := range 1000 {
			if name != "empty" {
				size := 20
				if i%100 == 0 {
					size = 3000 // overflow
				}
				must(t, tb.Insert(nil, make([]byte, size), int64(i*7919%1000)))
			}
		}
	}
	must(t, tx.Commit())
	tx = begin(t, src)
	a := open(t, tx, "a")
	for i := range 900 { // leaves free space, and the serial above the maximum
		must(t, a.Delete(int64(i+101)))
	}
	must(t, a.DropField("x"))
	must(t, tx.Commit())

	dst, _ := newPager(t, 512)
	r := beginRead(t, src)
	must(t, Copy(r, dst))
	must(t, r.Rollback())
	checkFile(t, dst)

	st := dst.Stats()
	if st.TxID < 10 || st.TxID > 50 {
		t.Fatalf("it made %d commits", st.TxID)
	}
	if free := st.FreePages + st.PendingPages + st.FreelistPages; free > 20 {
		t.Fatalf("%d free pages are left out of %d", free, st.NumPages)
	}
	if was := src.Stats().NumPages; st.NumPages > was*2/3 {
		t.Fatalf("from %d to %d pages", was, st.NumPages)
	}
	tx = begin(t, dst)
	a = open(t, tx, "a")
	must(t, a.Insert(nil, int64(5)))
	row, err := a.Get(int64(1001)) // the counter has been kept
	must(t, err)
	if len(row) != 2 || row[1] != int64(5) {
		t.Fatal(row)
	}
	must(t, tx.Commit())
	checkFile(t, dst)
}

func TestCopyErrors(t *testing.T) {
	src, _ := newPager(t, 512)
	dst, _ := newPager(t, 512)
	tx := begin(t, src)
	if err := Copy(tx, dst); err == nil {
		t.Fatal("a write transaction must not be copied")
	}
	_, err := tx.CreateTable(Def{Name: "a", Fields: []Field{{Name: "k", Kind: keyenc.Int64}}, Key: []KeyField{{Name: "k"}}})
	must(t, err)
	must(t, tx.Commit())
	r := beginRead(t, src)
	must(t, r.Rollback())
	wantErr(t, Copy(r, dst), pager.ErrTxDone)
	must(t, begin(t, dst).Rollback()) // no writer was left open
}
