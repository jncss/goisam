package table

import (
	"testing"

	"github.com/jncss/goisam/keyenc"
	"github.com/jncss/goisam/pager"
)

func TestCopyInBatches(t *testing.T) {
	defer func(n int) { copyBatch = n }(copyBatch)
	copyBatch = 5000

	src, _ := newPager(t, 512)
	tx := begin(t, src)
	for _, name := range []string{"a", "b", "buida"} {
		tb, err := tx.CreateTable(Def{
			Name:    name,
			Fields:  []Field{{Name: "id", Kind: keyenc.Int64, Serial: true}, {Name: "x", Kind: keyenc.Bytes}, {Name: "n", Kind: keyenc.Int64}},
			Key:     []KeyField{{Name: "id"}},
			Indexes: []Index{{Name: "n", Fields: []KeyField{{Name: "n", Desc: true}}}},
		})
		must(t, err)
		for i := range 1000 {
			if name != "buida" {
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
	for i := range 900 { // deixa espai lliure, i el serial per sobre del màxim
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
		t.Fatalf("ha fet %d commits", st.TxID)
	}
	if free := st.FreePages + st.PendingPages + st.FreelistPages; free > 20 {
		t.Fatalf("queden %d pàgines lliures de %d", free, st.NumPages)
	}
	if was := src.Stats().NumPages; st.NumPages > was*2/3 {
		t.Fatalf("de %d a %d pàgines", was, st.NumPages)
	}
	tx = begin(t, dst)
	a = open(t, tx, "a")
	must(t, a.Insert(nil, int64(5)))
	row, err := a.Get(int64(1001)) // el comptador s'ha conservat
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
		t.Fatal("no s'ha de poder copiar una transacció d'escriptura")
	}
	_, err := tx.CreateTable(Def{Name: "a", Fields: []Field{{Name: "k", Kind: keyenc.Int64}}, Key: []KeyField{{Name: "k"}}})
	must(t, err)
	must(t, tx.Commit())
	r := beginRead(t, src)
	must(t, r.Rollback())
	wantErr(t, Copy(r, dst), pager.ErrTxDone)
	must(t, begin(t, dst).Rollback()) // no ha quedat cap escriptor obert
}
