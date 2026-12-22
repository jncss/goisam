package pager

import (
	"bytes"
	"os"
	"testing"
)

// With an open reader, the file must only grow by the pages that the reader
// retains, not by the copies of the free list. And if a commit is left halfway,
// the previous meta must still have its list intact.
func TestLongReaderGrowsLinearly(t *testing.T) {
	const commits = 600
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: MinPageSize, NoSync: true})
	root := commitOne(t, p, 1)
	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	first, err := r.Read(root)
	if err != nil {
		t.Fatal(err)
	}
	first = bytes.Clone(first)
	firstRoot := root

	room := p.pageSize - flHeader - PageTrailer
	limit := uint64(MetaPages + 2 + commits + 2*((chunkHeader+maxSpanSize)*commits/room+2)) // a chunk per run
	for i := range commits {
		prev := root
		tx := mustBegin(t, p)
		if err := tx.Free(root); err != nil {
			t.Fatal(err)
		}
		root = mustAlloc(t, tx, byte(i))
		if err := tx.SetRoot(root); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		s := p.Stats()
		if s.NumPages > limit { // checked at every commit so as not to fill the disk
			t.Fatalf("commit %d: %d pages, at most %d (%+v)", i, s.NumPages, limit, s)
		}
		if i%20 == 0 {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			b[int(s.TxID%2)*MinPageSize+20] ^= 0xFF // the new meta did not reach the disk
			crash := tmpPath(t)
			if err := os.WriteFile(crash, b, 0o600); err != nil {
				t.Fatal(err)
			}
			q, err := Open(crash, nil)
			if err != nil {
				t.Fatalf("commit %d: %v", i, err)
			}
			if _, got, _ := readRoot(t, q); got != prev {
				t.Fatalf("commit %d: root %d, want %d", i, got, prev)
			}
			q.Close()
		}
	}
	p.cache = newCache(0) // so that it reads it from disk again
	if b, err := r.Read(firstRoot); err != nil || !bytes.Equal(b, first) {
		t.Fatalf("the reader has lost its page (%v)", err)
	}
}
