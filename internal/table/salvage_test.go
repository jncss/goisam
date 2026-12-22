package table

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jncss/goisam/internal/btree"
	"github.com/jncss/goisam/internal/keyenc"
	"github.com/jncss/goisam/internal/pager"
)

// needed is the pages that each record needs to be read, by table and key, and
// its values.
type needed struct {
	table string
	key   string
	row   string
	pages map[pager.PageID]bool
}

type spy struct {
	btree.Reader
	pages map[pager.PageID]bool
}

func (s spy) Read(id pager.PageID) ([]byte, error) {
	s.pages[id] = true
	return s.Reader.Read(id)
}

// allRecords reads a good file.
func allRecords(t *testing.T, path string) (recs []needed, pages, pageSize int) {
	t.Helper()
	p, err := pager.Open(path, &pager.Options{ReadOnly: true, ReadOld: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	tx, err := BeginRead(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := tx.Check(nil); err != nil {
		t.Fatal(err)
	}
	names, err := tx.Tables()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		tb, err := tx.Table(name)
		if err != nil {
			t.Fatal(err)
		}
		cat := map[pager.PageID]bool{}
		btree.View(spy{tx.r, cat}, tx.cat.Root()).Get([]byte(name))
		c := tb.primary.Cursor()
		for ok := c.First(); ok; ok = c.Next() {
			n := needed{table: name, pages: map[pager.PageID]bool{}}
			for id := range cat {
				n.pages[id] = true
			}
			key := slices.Clone(c.Key())
			rec, _, err := btree.View(spy{tx.r, n.pages}, tb.primary.Root()).Get(key)
			if err != nil {
				t.Fatal(err)
			}
			row, err := tb.decode(rec)
			if err != nil {
				t.Fatal(err)
			}
			pk, _ := tb.pk.spec.Decode(key)
			n.key, n.row = fmt.Sprintf("%#v", pk), fmt.Sprintf("%#v", row)
			recs = append(recs, n)
		}
	}
	st := p.Stats()
	return recs, int(st.NumPages), st.PageSize
}

// salvageBytes damages a copy of a file with change and salvages it.
func salvageBytes(t *testing.T, good []byte, change func(b []byte) []byte) (*SalvageReport, []needed) {
	t.Helper()
	dir := t.TempDir()
	bad, to := filepath.Join(dir, "bad.db"), filepath.Join(dir, "new.db")
	b := change(slices.Clone(good))
	if err := os.WriteFile(bad, b, 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := pager.OpenSalvage(bad)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := pager.Create(to, &pager.Options{PageSize: src.States()[0].PageSize(), NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	r, err := Salvage(src, dst)
	if err != nil {
		t.Fatal(err)
	}
	src.Close()
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(bad); err != nil || !slices.Equal(after, b) {
		t.Fatal("the damaged file has changed", err)
	}
	recs, _, _ := allRecords(t, to) // it also checks it
	return r, recs
}

// checkSalvage compares what has been saved with what there was. damaged tells
// which pages cannot be read.
func checkSalvage(t *testing.T, r *SalvageReport, want, got []needed, damaged func(pager.PageID) bool) {
	t.Helper()
	saved := map[string]string{}
	for _, n := range got {
		saved[n.table+n.key] = n.row
	}
	report := map[string]*SalvagedTable{}
	for _, tb := range r.Tables {
		report[tb.Name] = tb
	}
	there := map[string]bool{}
	for _, n := range want {
		id := n.table + n.key
		there[id] = true
		lost := false
		for p := range n.pages {
			lost = lost || damaged(p)
		}
		tb := report[n.table]
		row, ok := saved[id]
		switch {
		case !lost && (!ok || row != n.row):
			t.Errorf("%s %s was in good pages and is not as it was: %s", n.table, n.key, row)
		case ok && row != n.row && !tb.OldTable && tb.Old == 0:
			t.Errorf("%s %s has changed, and the report does not say so: %s", n.table, n.key, row)
		case !ok && tb == nil && !r.Catalog && !slices.Contains(r.Lost, n.table):
			t.Errorf("the table %s is not in the report", n.table)
		case !ok && tb != nil && !tb.OldTable && len(tb.Gaps) == 0 &&
			!slices.ContainsFunc(tb.Missing, func(k []any) bool { return fmt.Sprintf("%#v", k) == n.key }):
			t.Errorf("%s %s is missing and is not in the report", n.table, n.key)
		}
	}
	for _, n := range got {
		if tb := report[n.table]; !there[n.table+n.key] && !tb.OldTable && (tb.Old == 0 || tb.Exact) {
			t.Errorf("%s %s was not there", n.table, n.key)
		}
	}
	for _, tb := range r.Tables {
		for _, k := range tb.Missing {
			id := tb.Name + fmt.Sprintf("%#v", k)
			if _, ok := saved[id]; ok || !there[id] && !tb.OldTable {
				t.Errorf("%s is said to be missing: saved %v, there before %v", id, ok, there[id])
			}
		}
	}
}

// goldenPath makes a copy of the file of format 3 of testdata. The tests of
// other packages, which run at the same time, use that one too, and opening it
// locks it.
func goldenPath(t *testing.T) string {
	b, err := os.ReadFile("../../testdata/v0.9.0.goisam")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "v3.db")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// golden is the file of format 3 of testdata.
func golden(t *testing.T) (b []byte, recs []needed, pages, size int) {
	path := goldenPath(t)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	recs, pages, size = allRecords(t, path)
	return b, recs, pages, size
}

// golden4 is the same data in a file of format 4, with a state before the last
// commit: the last one rewrites a record of each five, and deletes the ones that
// no other refers to.
func golden4(t *testing.T) (b []byte, recs []needed, pages, size int) {
	path := filepath.Join(t.TempDir(), "v4.db")
	src, err := pager.Open(goldenPath(t), &pager.Options{ReadOnly: true, ReadOld: true})
	if err != nil {
		t.Fatal(err)
	}
	rtx, err := BeginRead(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := pager.Create(path, &pager.Options{PageSize: src.PageSize(), NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := Copy(rtx, dst); err != nil {
		t.Fatal(err)
	}
	rtx.Rollback()
	src.Close()

	before := dst.Stats().TxID
	tx, err := BeginWrite(dst, nil)
	if err != nil {
		t.Fatal(err)
	}
	names, err := tx.Tables()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		tb, err := tx.Table(name)
		if err != nil {
			t.Fatal(err)
		}
		var rows, pks [][]any
		c := tb.primary.Cursor()
		for i, ok := 0, c.First(); ok; i, ok = i+1, c.Next() {
			if i%5 == 0 {
				val, err := c.Value()
				if err != nil {
					t.Fatal(err)
				}
				row, err := tb.decode(val)
				if err != nil {
					t.Fatal(err)
				}
				pk, err := tb.pk.spec.Decode(c.Key())
				if err != nil {
					t.Fatal(err)
				}
				rows, pks = append(rows, row), append(pks, pk)
			}
		}
		for i, row := range rows {
			if err := tb.Update(row...); err != nil {
				t.Fatal(err)
			}
			if i%2 == 1 {
				_ = tb.Delete(pks[i]...) // if some record refers to it, it stays
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if dst.Stats().TxID != before+1 {
		t.Fatal("the last commit has not written anything")
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	if b, err = os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	recs, pages, size = allRecords(t, path)
	return b, recs, pages, size
}

// TestSalvageEachPage damages every page of a file, one at a time.
func TestSalvageEachPage(t *testing.T) {
	for _, f := range []struct {
		name   string
		golden func(*testing.T) ([]byte, []needed, int, int)
	}{{"format 3", golden}, {"format 4", golden4}} {
		t.Run(f.name, func(t *testing.T) {
			good, want, pages, size := f.golden(t)
			for id := 2; id < pages; id++ {
				r, got := salvageBytes(t, good, func(b []byte) []byte { b[id*size+100] ^= 0xff; return b })
				checkSalvage(t, r, want, got, func(p pager.PageID) bool { return int(p) == id })
				if t.Failed() {
					t.Fatalf("page %d: %+v", id, r)
				}
			}
			// Without damage, everything is there.
			r, got := salvageBytes(t, good, func(b []byte) []byte { return b })
			checkSalvage(t, r, want, got, func(pager.PageID) bool { return false })
			if len(got) != len(want) || r.Catalog {
				t.Fatalf("%+v", r)
			}
		})
	}
}

// TestSalvageMany damages several pages, and cuts the file short.
func TestSalvageMany(t *testing.T) {
	for _, f := range []struct {
		name   string
		golden func(*testing.T) ([]byte, []needed, int, int)
	}{{"format 3", golden}, {"format 4", golden4}} {
		t.Run(f.name, func(t *testing.T) {
			good, want, pages, size := f.golden(t)
			rng := rand.New(rand.NewSource(1))
			for round := range 150 {
				bad := map[pager.PageID]bool{}
				for range 1 + rng.Intn(20) {
					bad[pager.PageID(2+rng.Intn(pages-2))] = true
				}
				end := pages
				if round%3 == 0 {
					end = 2 + rng.Intn(pages-2)
				}
				r, got := salvageBytes(t, good, func(b []byte) []byte {
					for id := range bad {
						clear(b[int(id)*size : (int(id)+1)*size])
					}
					return b[:end*size]
				})
				checkSalvage(t, r, want, got, func(p pager.PageID) bool { return bad[p] || int(p) >= end })
				if t.Failed() {
					t.Fatalf("round %d: %v, %d pages: %+v", round, bad, end, r)
				}
			}
		})
	}
}

// TestSalvageOld damages what the last commit wrote: it was better before it.
func TestSalvageOld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	p, err := pager.Create(path, &pager.Options{PageSize: 512})
	if err != nil {
		t.Fatal(err)
	}
	commit := func(f func(tb *Table) error) {
		t.Helper()
		tx, err := BeginWrite(p, nil)
		if err != nil {
			t.Fatal(err)
		}
		tb, err := tx.Table("t")
		if err != nil {
			tb, err = tx.CreateTable(Def{
				Name:    "t",
				Fields:  []Field{{Name: "id", Kind: keyenc.Int64, Serial: true}, {Name: "v", Kind: keyenc.String}},
				Key:     []KeyField{{Name: "id"}},
				Indexes: []Index{{Name: "v", Fields: []KeyField{{Name: "v"}}, Unique: true}},
			})
		}
		if err == nil {
			err = f(tb)
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	commit(func(tb *Table) error {
		for i := range 200 {
			if err := tb.Insert(nil, fmt.Sprintf("value %d %s", i+1, strings.Repeat("x", 30))); err != nil {
				return err
			}
		}
		return nil
	})
	before := p.Stats().NumPages
	commit(func(tb *Table) error {
		if err := tb.Update(int64(100), "changed"); err != nil {
			return err
		}
		return tb.Delete(int64(101))
	})
	tx, err := BeginRead(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	tb, err := tx.Table("t")
	if err != nil {
		t.Fatal(err)
	}
	pages := map[pager.PageID]bool{}
	key, _ := tb.pk.spec.Encode(nil, int64(100))
	btree.View(spy{tx.r, pages}, tb.primary.Root()).Get(key)
	root := tb.primary.Root()
	tx.Rollback()
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for id := range pages {
		if uint64(id) < before {
			continue // it was not written by the last commit
		}
		n++
		r, got := salvageBytes(t, good, func(b []byte) []byte { b[int(id)*512+50] ^= 1; return b })
		tr := r.Tables[0]
		// 101 was deleted by the last commit, and the index knows it.
		if len(got) != 199 || tr.Saved != 199 || tr.Old == 0 || !tr.Exact || len(tr.Missing) != 0 || tr.OldTable {
			t.Fatalf("page %d (root %d): %d records, %+v", id, root, len(got), tr)
		}
	}
	if n < 2 {
		t.Fatalf("only %d pages tried", n)
	}
	// Without the last meta page, the state is the one before.
	r, got := salvageBytes(t, good, func(b []byte) []byte {
		for _, off := range []int{0, 512} {
			if m := b[off+16]; m == max(b[16], b[512+16]) {
				b[off+20] ^= 1
			}
		}
		return b
	})
	if len(got) != 200 {
		t.Fatalf("%d records, %+v", len(got), r.Tables[0])
	}
}

// TestSalvageBig has no indexes to tell what is missing, and is saved in several
// commits.
func TestSalvageBig(t *testing.T) {
	defer func(n int) { copyBatch = n }(copyBatch)
	copyBatch = 10_000
	path := filepath.Join(t.TempDir(), "data.db")
	p, err := pager.Create(path, &pager.Options{PageSize: 512, NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := BeginWrite(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	tb, err := tx.CreateTable(Def{Name: "t", Fields: []Field{{Name: "id", Kind: keyenc.Int64}, {Name: "v", Kind: keyenc.Bytes}},
		Key: []KeyField{{Name: "id", Desc: true}}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3000 {
		if err := tb.Insert(int64(i), make([]byte, 20)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want, pages, _ := allRecords(t, path)
	rng := rand.New(rand.NewSource(2))
	gaps := false
	for range 20 {
		id := 2 + rng.Intn(pages-2)
		r, got := salvageBytes(t, good, func(b []byte) []byte { b[id*512+60] ^= 1; return b })
		checkSalvage(t, r, want, got, func(p pager.PageID) bool { return int(p) == id })
		if len(r.Tables) == 1 && len(got) < len(want) {
			g := r.Tables[0].Gaps
			if r.Tables[0].Exact || len(g) != 1 {
				t.Fatalf("page %d: %+v", id, r.Tables[0])
			}
			if a, b := g[0].After, g[0].Before; a != nil && b != nil {
				gaps = true
				if int(a[0].(int64)-b[0].(int64))-1 != len(want)-len(got) {
					t.Fatalf("the gap %v-%v does not have %d records", a, b, len(want)-len(got))
				}
			}
		}
	}
	if !gaps {
		t.Fatal("no gap has been seen")
	}
}

// TestSalvageReusedPage: a writer that died had reused, for the same leaves,
// some pages of the state before the last commit. They have a good checksum,
// the same keys in the same order and range, and other values: only their txid
// tells that they are not of that state.
func TestSalvageReusedPage(t *testing.T) {
	const size = 512
	path := filepath.Join(t.TempDir(), "data.db")
	p, err := pager.Create(path, &pager.Options{PageSize: size})
	if err != nil {
		t.Fatal(err)
	}
	def := Def{
		Name:   "t",
		Fields: []Field{{Name: "id", Kind: keyenc.Int64}, {Name: "v", Kind: keyenc.String}},
		Key:    []KeyField{{Name: "id"}},
	}
	write := func(v string) {
		t.Helper()
		tx, err := BeginWrite(p, nil)
		if err != nil {
			t.Fatal(err)
		}
		tb, err := tx.Table("t")
		if err != nil {
			if tb, err = tx.CreateTable(def); err != nil {
				t.Fatal(err)
			}
		}
		for i := range 200 {
			if err := tb.Upsert(int64(i), fmt.Sprintf("%s %d %s", v, i, strings.Repeat("x", 20))); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	write("first")  // the state before: transaction 1
	write("second") // the last state: transaction 2, which frees the pages of the first
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var spoilt int
	r, got := salvageBytes(t, good, func(b []byte) []byte {
		le := binary.LittleEndian
		leaves := 0
		for id := 2; id < len(b)/size; id++ {
			page := b[id*size : (id+1)*size]
			tx := le.Uint64(page[size-pager.PageTrailer:])
			switch {
			case page[4] != 1: // only the leaves
			case tx == 2 && bytes.Contains(page, []byte("second ")):
				page[100] ^= 0xff // all the records of the last state are lost
			case tx == 1 && bytes.Contains(page, []byte("first ")):
				if leaves++; leaves%2 == 0 {
					// Half of the leaves of the state before, rewritten by transaction 3.
					copy(page, bytes.ReplaceAll(page, []byte("first "), []byte("spoil ")))
					le.PutUint64(page[size-pager.PageTrailer:], 3)
					var n [8]byte
					le.PutUint64(n[:], uint64(id))
					table := crc32.MakeTable(crc32.Castagnoli)
					le.PutUint32(page, crc32.Update(crc32.Checksum(n[:], table), table, page[pager.PageHeader:]))
					spoilt++
				}
			}
		}
		return b
	})
	if spoilt < 2 {
		t.Fatalf("only %d leaves rewritten", spoilt)
	}
	for _, n := range got {
		if !strings.Contains(n.row, `"first `) {
			t.Fatalf("record %s is not of the state before: %s", n.key, n.row)
		}
	}
	if len(r.Tables) != 1 {
		t.Fatalf("%+v", r)
	}
	if tr := r.Tables[0]; len(got) == 0 || len(got) == 200 || tr.Saved != len(got) || len(tr.Gaps) == 0 {
		t.Fatalf("%d records saved: %+v", len(got), tr)
	}
}
