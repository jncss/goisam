package pager

import (
	"bytes"
	"errors"
	"maps"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestSpans(t *testing.T) {
	s := spansOf([]PageID{9, 3, 4, 5, 7, 8, 20})
	if want := (spans{{3, 3}, {7, 3}, {20, 1}}); !slices.Equal(s, want) {
		t.Fatalf("spansOf: %v, want %v", s, want)
	}
	if s.count() != 7 {
		t.Fatal(s.count())
	}
	u, ok := union(s, spans{{6, 1}, {21, 2}})
	if want := (spans{{3, 7}, {20, 3}}); !ok || !slices.Equal(u, want) {
		t.Fatalf("union: %v %v, want %v", u, ok, want)
	}
	if s[0] != (span{3, 3}) {
		t.Fatal("union has changed its arguments")
	}
	if _, ok := union(s, spans{{5, 2}}); ok {
		t.Fatal("an overlap was not seen")
	}
	for _, want := range []PageID{22, 21, 20, 9} {
		if got := u.pop(); got != want {
			t.Fatalf("pop: %d, want %d", got, want)
		}
	}
	if want := (spans{{3, 6}}); !slices.Equal(u, want) {
		t.Fatalf("after pop: %v", u)
	}
}

// What packFreelist writes, parseFreelist reads back, whatever the runs.
func TestFreelistRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for _, ps := range []int{MinPageSize, 4096} {
		p := &Pager{pageSize: ps}
		for range 200 {
			const n = 1 << 62
			want := map[uint64]spans{}
			var runs []freeRun
			for txid := range uint64(rng.Intn(6)) {
				var ids []PageID
				id := PageID(MetaPages + rng.Intn(3))
				for range rng.Intn(2000) {
					switch rng.Intn(4) {
					case 0:
						id += PageID(rng.Int63n(1 << 36)) // a long gap
					default:
						id += PageID(1 + rng.Intn(3))
					}
					ids = append(ids, id)
				}
				if len(ids) > 0 {
					want[txid] = spansOf(ids)
					runs = append(runs, freeRun{txid, want[txid]})
				}
			}
			got := map[uint64]spans{}
			for i, pg := range p.packFreelist(runs) {
				buf := make([]byte, ps)
				marshalFreelist(buf, pg, 0)
				sealPage(PageID(i+2), buf, 9)
				if err := parseFreelist(PageID(i+2), buf, 9, n, func(txid uint64, sp span) {
					got[txid] = append(got[txid], sp)
				}); err != nil {
					t.Fatal(err)
				}
			}
			for k, v := range got {
				got[k], _ = normalize(v)
			}
			if !maps.EqualFunc(got, want, slices.Equal) {
				t.Fatalf("page size %d: got %v, want %v", ps, got, want)
			}
		}
	}
}

// A page that says it was written after the snapshot that reads it is not of
// that snapshot: it is damage, even if its checksum is right.
func TestPageFromTheFuture(t *testing.T) {
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: MinPageSize})
	commitOne(t, p, 1)
	commitOne(t, p, 2)
	p.Close()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The current root, rewritten as by transaction 99.
	m, err := readMetaAt(bytes.NewReader(b), 0)
	if m2, err2 := readMetaAt(bytes.NewReader(b), MinPageSize); err != nil || err2 == nil && m2.TxID > m.TxID {
		m = m2
	}
	page := b[int(m.Root)*MinPageSize:][:MinPageSize]
	sealPage(m.Root, page, 99)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	p = mustOpen(t, path, nil)
	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(r.Root()); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "transaction 99") {
		t.Fatalf("got %v", err)
	}
	r.Close()
	p.Close()

	// recover takes it as damaged in the last state.
	s, err := OpenSalvage(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	last := s.States()[0]
	if _, err := last.Read(last.Root()); !errors.Is(err, ErrCorrupt) || !slices.Contains(s.Damaged(), m.Root) {
		t.Fatalf("salvage: %v, damaged %v", err, s.Damaged())
	}
}
