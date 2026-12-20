package pager

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

// freeRun is a set of pages freed by transaction txid.
type freeRun struct {
	txid uint64
	ids  []PageID
}

const runHeader = 2 // txid and count, in 8-byte words

// flCapacity is how many 8-byte words fit in a page of the list.
func (p *Pager) flCapacity() int { return (p.pageSize - flHeader) / 8 }

// packFreelist distributes the runs into pages, splitting those that do not
// fit.
func (p *Pager) packFreelist(runs []freeRun) [][]freeRun {
	var pages [][]freeRun
	left := 0
	for _, r := range runs {
		for len(r.ids) > 0 {
			if left <= runHeader {
				pages = append(pages, nil)
				left = p.flCapacity()
			}
			n := min(len(r.ids), left-runHeader)
			last := &pages[len(pages)-1]
			*last = append(*last, freeRun{r.txid, r.ids[:n]})
			r.ids = r.ids[n:]
			left -= runHeader + n
		}
	}
	return pages
}

func marshalFreelist(page []byte, runs []freeRun) {
	le := binary.LittleEndian
	le.PutUint32(page[4:], uint32(len(runs)))
	b := page[flHeader:]
	put := func(v uint64) {
		le.PutUint64(b, v)
		b = b[8:]
	}
	for _, r := range runs {
		put(r.txid)
		put(uint64(len(r.ids)))
		for _, id := range r.ids {
			put(uint64(id))
		}
	}
}

// loadFreelist reads the free list of p.meta. Only the holder of the write turn
// can do it: another process could reuse its pages.
func (p *Pager) loadFreelist() error {
	le := binary.LittleEndian
	buf := make([]byte, p.pageSize)
	n := p.meta.NumPages
	p.free, p.flPages, p.pending = nil, nil, make(map[uint64][]PageID)
	p.flTxID = unknownTxID
	var all []PageID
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
		b := buf[flHeader:]
		for range le.Uint32(buf[4:]) {
			if len(b) < 8*runHeader {
				return fmt.Errorf("%w: free list page %d with too many runs", ErrCorrupt, id)
			}
			txid, count := le.Uint64(b), le.Uint64(b[8:])
			b = b[8*runHeader:]
			if count > uint64(len(b)/8) || txid > p.meta.TxID {
				return fmt.Errorf("%w: wrong run in free list page %d", ErrCorrupt, id)
			}
			for range count {
				x := PageID(le.Uint64(b))
				b = b[8:]
				if x < MetaPages || x >= n {
					return fmt.Errorf("%w: free page %d out of range", ErrCorrupt, x)
				}
				all = append(all, x)
				if txid == reusable {
					p.free = append(p.free, x)
				} else {
					p.pending[txid] = append(p.pending[txid], x)
				}
			}
		}
		p.flPages = append(p.flPages, id)
		id = PageID(le.Uint64(buf[8:]))
	}
	slices.Sort(p.free)
	all = append(all, p.flPages...)
	slices.Sort(all)
	for i := 1; i < len(all); i++ {
		if all[i] == all[i-1] {
			return fmt.Errorf("%w: page %d is twice in the free list", ErrCorrupt, all[i])
		}
	}
	p.flTxID = p.meta.TxID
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
