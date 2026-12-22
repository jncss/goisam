package pager

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

// span is a run of consecutive pages: [start, start+n).
type span struct{ start, n PageID }

func (s span) end() PageID { return s.start + s.n }

// spans is a set of pages, as spans sorted by start that neither overlap nor
// touch. The free list keeps the pages so, in memory and in the file: the
// pages freed together are usually consecutive, and a set of millions of pages
// takes a few spans.
type spans []span

// spansOf makes a set of ids, which must not repeat.
func spansOf(ids []PageID) spans {
	if len(ids) == 0 {
		return nil
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	var s spans
	for _, id := range sorted {
		if k := len(s) - 1; k >= 0 && s[k].end() == id {
			s[k].n++
		} else {
			s = append(s, span{id, 1})
		}
	}
	return s
}

// count is the number of pages.
func (s spans) count() int {
	n := 0
	for _, sp := range s {
		n += int(sp.n)
	}
	return n
}

// pop takes the highest page. The set must not be empty.
func (s *spans) pop() PageID {
	k := len(*s) - 1
	sp := &(*s)[k]
	sp.n--
	id := sp.end()
	if sp.n == 0 {
		*s = (*s)[:k]
	}
	return id
}

// union returns a new set with the pages of a and b, which do not share the
// backing array of either. ok is false if a page was in both.
func union(a, b spans) (u spans, ok bool) {
	all := make([]span, 0, len(a)+len(b))
	all = append(all, a...)
	all = append(all, b...)
	return normalize(all)
}

// normalize sorts the spans and joins those that touch, in place. ok is false
// if two of them overlap: then they are joined too.
func normalize(all []span) (s spans, ok bool) {
	slices.SortFunc(all, func(x, y span) int { return cmp.Compare(x.start, y.start) })
	ok = true
	s = all[:0]
	for _, sp := range all {
		k := len(s) - 1
		switch {
		case k < 0 || s[k].end() < sp.start:
			s = append(s, sp)
		default:
			if s[k].end() > sp.start {
				ok = false
			}
			s[k].n = max(s[k].end(), sp.end()) - s[k].start
		}
	}
	return s, ok
}

// freeRun is a set of pages freed by transaction txid.
type freeRun struct {
	txid  uint64
	pages spans
}

// flPage is the content of a page of the free list, from flHeader on.
type flPage struct {
	chunks int
	data   []byte
}

const (
	chunkHeader = 12                        // txid u64, size u32
	maxSpanSize = 2 * binary.MaxVarintLen64 // the longest encoded span
)

// packFreelist distributes the runs into pages, in chunks. A run that does not
// fit in a page goes on in the next one, in another chunk.
func (p *Pager) packFreelist(runs []freeRun) []flPage {
	room := p.pageSize - flHeader - PageTrailer
	var pages []flPage
	var tmp [maxSpanSize]byte
	for _, r := range runs {
		size := -1 // where the size of the open chunk is, in the last page; -1 if there is none
		var prev PageID
		for i := 0; i < len(r.pages); {
			if size < 0 {
				if len(pages) == 0 || room-len(pages[len(pages)-1].data) < chunkHeader+maxSpanSize {
					pages = append(pages, flPage{data: make([]byte, 0, room)})
				}
				pg := &pages[len(pages)-1]
				pg.chunks++
				pg.data = binary.LittleEndian.AppendUint64(pg.data, r.txid)
				size = len(pg.data)
				pg.data = binary.LittleEndian.AppendUint32(pg.data, 0)
				prev = 0
			}
			pg := &pages[len(pages)-1]
			sp := r.pages[i]
			e := binary.AppendUvarint(tmp[:0], uint64(sp.start-prev))
			e = binary.AppendUvarint(e, uint64(sp.n))
			if len(pg.data)+len(e) > room {
				size = -1
				continue
			}
			pg.data = append(pg.data, e...)
			binary.LittleEndian.PutUint32(pg.data[size:], uint32(len(pg.data)-size-4))
			prev = sp.end()
			i++
		}
	}
	return pages
}

func marshalFreelist(page []byte, pg flPage, next PageID) {
	le := binary.LittleEndian
	page[4] = KindFreelist
	le.PutUint64(page[8:], uint64(next))
	le.PutUint32(page[16:], uint32(pg.chunks))
	copy(page[flHeader:], pg.data)
}

// loadFreelist reads the free list of p.meta. Only the holder of the write turn
// can do it: another process could reuse its pages.
func (p *Pager) loadFreelist() error {
	le := binary.LittleEndian
	buf := make([]byte, p.pageSize)
	n := p.meta.NumPages
	p.free, p.flPages, p.pending = nil, nil, make(map[uint64]spans)
	p.flTxID = unknownTxID
	runs := make(map[uint64][]span)
	for id, steps := p.meta.Freelist, PageID(0); id != 0; steps++ {
		if steps > n {
			return fmt.Errorf("%w: cycle in the free list", ErrCorrupt)
		}
		if id < MetaPages || id >= n {
			return fmt.Errorf("%w: free list page %d out of range", ErrCorrupt, id)
		}
		if _, err := p.d.ReadAt(buf, int64(id)*int64(p.pageSize)); err != nil {
			return fmt.Errorf("goisam: reading the free list: %w", err)
		}
		if !pageIntact(id, buf) {
			return fmt.Errorf("%w: wrong checksum in free list page %d", ErrCorrupt, id)
		}
		if err := parseFreelist(id, buf, p.meta.TxID, n, func(txid uint64, sp span) {
			runs[txid] = append(runs[txid], sp)
		}); err != nil {
			return err
		}
		p.flPages = append(p.flPages, id)
		id = PageID(le.Uint64(buf[8:]))
	}
	var all []span
	for txid, r := range runs {
		s, ok := normalize(slices.Clone(r))
		if !ok {
			return fmt.Errorf("%w: a page is twice in the free list", ErrCorrupt)
		}
		if txid == reusable {
			p.free = s
		} else {
			p.pending[txid] = s
		}
		all = append(all, r...)
	}
	for _, id := range p.flPages {
		all = append(all, span{id, 1})
	}
	if _, ok := normalize(all); !ok {
		return fmt.Errorf("%w: a page is twice in the free list", ErrCorrupt)
	}
	p.flTxID = p.meta.TxID
	return nil
}

// parseFreelist reads the spans of a page of the free list of the meta with
// this txid and n pages, and gives them to add.
func parseFreelist(id PageID, buf []byte, txid uint64, n PageID, add func(txid uint64, sp span)) error {
	le := binary.LittleEndian
	bad := func(what string) error {
		return fmt.Errorf("%w: free list page %d: %s", ErrCorrupt, id, what)
	}
	if buf[4] != KindFreelist {
		return bad("it is not of the free list")
	}
	if w := pageTxID(buf); w == 0 || w > txid {
		return bad(fmt.Sprintf("written by transaction %d", w))
	}
	b := buf[flHeader : len(buf)-PageTrailer]
	for range le.Uint32(buf[16:]) {
		if len(b) < chunkHeader {
			return bad("too many chunks")
		}
		freedBy, size := le.Uint64(b), le.Uint32(b[8:])
		b = b[chunkHeader:]
		if size > uint32(len(b)) || freedBy > txid {
			return bad("wrong chunk")
		}
		data := b[:size]
		b = b[size:]
		var prev uint64
		for len(data) > 0 {
			gap, k1 := binary.Uvarint(data)
			if k1 <= 0 {
				return bad("wrong span")
			}
			count, k2 := binary.Uvarint(data[k1:])
			if k2 <= 0 {
				return bad("wrong span")
			}
			data = data[k1+k2:]
			start := prev + gap
			if start < prev || start < MetaPages || start >= uint64(n) || count == 0 || count > uint64(n)-start {
				return bad(fmt.Sprintf("span of %d pages from %d out of range", count, start))
			}
			add(freedBy, span{PageID(start), PageID(count)})
			prev = start + count
		}
	}
	return nil
}

// minReader is the oldest reader of this process. p.mu must be held.
func (p *Pager) minReader() uint64 {
	m := uint64(math.MaxUint64)
	for txid := range p.readers {
		m = min(m, txid)
	}
	return m
}
