package pager

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

// freeRun són pàgines alliberades per la transacció txid.
type freeRun struct {
	txid uint64
	ids  []PageID
}

const runHeader = 2 // txid i count, en paraules de 8 bytes

// flCapacity són les paraules de 8 bytes que caben a una pàgina de la llista.
func (p *Pager) flCapacity() int { return (p.pageSize - flHeader) / 8 }

// packFreelist reparteix els trams en pàgines, i parteix els que no hi caben.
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

// loadFreelist llegeix la llista de lliures de p.meta. Només ho pot fer qui té
// el torn d'escriptura: un altre procés en podria reutilitzar les pàgines.
func (p *Pager) loadFreelist() error {
	le := binary.LittleEndian
	buf := make([]byte, p.pageSize)
	n := p.meta.NumPages
	p.free, p.flPages, p.pending = nil, nil, make(map[uint64][]PageID)
	p.flTxID = unknownTxID
	var all []PageID
	for id, steps := p.meta.Freelist, PageID(0); id != 0; steps++ {
		if steps > n {
			return fmt.Errorf("%w: cicle a la llista de lliures", ErrCorrupt)
		}
		if id < MetaPages || id >= n {
			return fmt.Errorf("%w: pàgina %d de la llista de lliures fora de rang", ErrCorrupt, id)
		}
		if _, err := p.d.ReadAt(buf, int64(id)*int64(p.pageSize)); err != nil {
			return fmt.Errorf("pager: llegint llista de lliures: %w", err)
		}
		if !pageIntact(id, buf) {
			return fmt.Errorf("%w: checksum incorrecte a la pàgina de lliures %d", ErrCorrupt, id)
		}
		b := buf[flHeader:]
		for range le.Uint32(buf[4:]) {
			if len(b) < 8*runHeader {
				return fmt.Errorf("%w: pàgina de lliures %d amb massa trams", ErrCorrupt, id)
			}
			txid, count := le.Uint64(b), le.Uint64(b[8:])
			b = b[8*runHeader:]
			if count > uint64(len(b)/8) || txid > p.meta.TxID {
				return fmt.Errorf("%w: tram incorrecte a la pàgina de lliures %d", ErrCorrupt, id)
			}
			for range count {
				x := PageID(le.Uint64(b))
				b = b[8:]
				if x < MetaPages || x >= n {
					return fmt.Errorf("%w: pàgina lliure %d fora de rang", ErrCorrupt, x)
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
			return fmt.Errorf("%w: pàgina %d duplicada a la llista de lliures", ErrCorrupt, all[i])
		}
	}
	p.flTxID = p.meta.TxID
	return nil
}

// minReader és el lector més antic d'aquest procés. Cal tenir p.mu.
func (p *Pager) minReader() uint64 {
	m := uint64(math.MaxUint64)
	for txid := range p.readers {
		m = min(m, txid)
	}
	return m
}
