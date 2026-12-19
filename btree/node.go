package btree

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/jncss/goisam/pager"
)

const (
	kindLeaf     = 1
	kindInterior = 2

	headerSize = 16
	slotSize   = 2

	leafCellHeader     = 4  // klen u16, vlen u16
	interiorCellHeader = 10 // child u64, klen u16

	// overflowBit, al camp vlen, marca que la cel·la no conté el valor sinó un
	// overflowRef.
	overflowBit = 0x8000
)

var le = binary.LittleEndian

// corruption és el valor de panic intern quan una pàgina té una estructura
// impossible. Les funcions públiques el recuperen i el tornen com a
// ErrCorrupt; qualsevol altre panic és un error de programació i es propaga.
type corruption struct{ msg string }

func corrupt(format string, args ...any) {
	panic(corruption{fmt.Sprintf(format, args...)})
}

func catch(err *error) {
	switch r := recover().(type) {
	case nil:
	case corruption:
		*err = fmt.Errorf("%w: %s", ErrCorrupt, r.msg)
	default:
		panic(r)
	}
}

// node és una slotted page. Vegeu-ne el format a la documentació del paquet.
type node []byte

func (n node) init(kind byte) {
	clear(n[:headerSize])
	n[4] = kind
	n.setCellStart(len(n))
}

func (n node) kind() byte         { return n[4] }
func (n node) isLeaf() bool       { return n.kind() == kindLeaf }
func (n node) count() int         { return int(le.Uint16(n[6:])) }
func (n node) setCount(c int)     { le.PutUint16(n[6:], uint16(c)) }
func (n node) cellStart() int     { return int(le.Uint32(n[8:])) }
func (n node) setCellStart(v int) { le.PutUint32(n[8:], uint32(v)) }
func (n node) live() int          { return int(le.Uint32(n[12:])) }
func (n node) setLive(v int)      { le.PutUint32(n[12:], uint32(v)) }

// capacity són els bytes disponibles per a slots i cel·les.
func (n node) capacity() int { return len(n) - headerSize }

// size són els bytes de la capacitat realment ocupats (sense fragmentació).
func (n node) size() int { return slotSize*n.count() + n.live() }

func (n node) slotsEnd() int { return headerSize + slotSize*n.count() }

// minCount és el mínim de cel·les d'un node ben format.
func (n node) minCount() int {
	if n.isLeaf() {
		return 1
	}
	return 2
}

// validate comprova la capçalera en O(1). Les cel·les es comproven a mesura
// que s'hi accedeix.
func (n node) validate(id pager.PageID) {
	if n.kind() != kindLeaf && n.kind() != kindInterior {
		corrupt("pàgina %d: tipus %d desconegut", id, n.kind())
	}
	if n.count() < n.minCount() {
		corrupt("pàgina %d: només té %d cel·les", id, n.count())
	}
	cs := n.cellStart()
	if cs < n.slotsEnd() || cs > len(n) || n.live() > len(n)-cs {
		corrupt("pàgina %d: capçalera incoherent", id)
	}
	if !n.isLeaf() && len(n.key(0)) != 0 {
		corrupt("pàgina %d: la primera clau d'un node interior ha de ser buida", id)
	}
}

func (n node) cellOffset(i int) int { return int(le.Uint16(n[headerSize+slotSize*i:])) }

// cell retorna els bytes crus de la cel·la i.
func (n node) cell(i int) []byte {
	off := n.cellOffset(i)
	hdr := interiorCellHeader
	if n.isLeaf() {
		hdr = leafCellHeader
	}
	if off < n.slotsEnd() || off+hdr > len(n) {
		corrupt("cel·la %d fora de la pàgina", i)
	}
	size := hdr
	if n.isLeaf() {
		vlen := int(le.Uint16(n[off+2:]))
		if vlen&overflowBit != 0 {
			if vlen &^= overflowBit; vlen != overflowRefSize {
				corrupt("cel·la %d: referència d'overflow de %d bytes", i, vlen)
			}
		}
		size += int(le.Uint16(n[off:])) + vlen
	} else {
		size += int(le.Uint16(n[off+8:]))
	}
	if off+size > len(n) {
		corrupt("cel·la %d fora de la pàgina", i)
	}
	return n[off : off+size : off+size]
}

func (n node) key(i int) []byte {
	if n.isLeaf() {
		return leafCellKey(n.cell(i))
	}
	return n.cell(i)[interiorCellHeader:]
}

// payload retorna el valor de la cel·la o, si overflow és cert, la referència
// a la cadena on és.
func (n node) payload(i int) (b []byte, overflow bool) {
	c := n.cell(i)
	return c[leafCellHeader+int(le.Uint16(c)):], le.Uint16(c[2:])&overflowBit != 0
}

func (n node) child(i int) pager.PageID { return cellChild(n.cell(i)) }

func (n node) setChild(i int, id pager.PageID) { le.PutUint64(n.cell(i), uint64(id)) }

func leafCellKey(c []byte) []byte {
	end := leafCellHeader + int(le.Uint16(c))
	return c[leafCellHeader:end:end]
}

func cellChild(c []byte) pager.PageID { return pager.PageID(le.Uint64(c)) }

func appendLeafCell(dst, key, val []byte) []byte {
	dst = le.AppendUint16(dst, uint16(len(key)))
	dst = le.AppendUint16(dst, uint16(len(val)))
	dst = append(dst, key...)
	return append(dst, val...)
}

func interiorCell(key []byte, child pager.PageID) []byte {
	c := make([]byte, 0, interiorCellHeader+len(key))
	c = le.AppendUint64(c, uint64(child))
	c = le.AppendUint16(c, uint16(len(key)))
	return append(c, key...)
}

// lowerBound retorna el primer índex amb clau >= key, i si és igual.
func (n node) lowerBound(key []byte) (int, bool) {
	lo, hi := 0, n.count()
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		switch c := bytes.Compare(n.key(mid), key); {
		case c == 0:
			return mid, true
		case c < 0:
			lo = mid + 1
		default:
			hi = mid
		}
	}
	return lo, false
}

// childIndex retorna el fill d'un node interior que cobreix key: l'últim amb
// separador <= key. El primer separador és buit, és a dir, -infinit.
func (n node) childIndex(key []byte) int {
	i, exact := n.lowerBound(key)
	if exact {
		return i
	}
	return i - 1
}

// insert posa la cel·la a la posició i, compactant si cal. Retorna false,
// sense tocar res, si no hi cap.
func (n node) insert(i int, cell, scratch []byte) bool {
	if n.size()+slotSize+len(cell) > n.capacity() {
		return false
	}
	if n.cellStart()-n.slotsEnd() < slotSize+len(cell) {
		n.compact(scratch)
	}
	start := n.cellStart() - len(cell)
	if start < n.slotsEnd()+slotSize {
		corrupt("espai lliure incoherent")
	}
	copy(n[start:], cell)
	pos := headerSize + slotSize*i
	copy(n[pos+slotSize:n.slotsEnd()+slotSize], n[pos:n.slotsEnd()])
	le.PutUint16(n[pos:], uint16(start))
	n.setCount(n.count() + 1)
	n.setCellStart(start)
	n.setLive(n.live() + len(cell))
	return true
}

// remove treu la cel·la i. L'espai es recupera en la pròxima compactació.
func (n node) remove(i int) {
	size := len(n.cell(i))
	if size > n.live() {
		corrupt("comptador de bytes vius incoherent")
	}
	pos := headerSize + slotSize*i
	copy(n[pos:], n[pos+slotSize:n.slotsEnd()])
	n.setCount(n.count() - 1)
	n.setLive(n.live() - size)
}

func (n node) compact(scratch []byte) {
	old := node(scratch[:len(n)])
	copy(old, n)
	n.build(old.kind(), old.cells(nil))
}

// cells afegeix a dst totes les cel·les (àlies de la pàgina).
func (n node) cells(dst [][]byte) [][]byte {
	for i := range n.count() {
		dst = append(dst, n.cell(i))
	}
	return dst
}

// build reescriu la pàgina sencera. Les cel·les no poden ser àlies de n.
func (n node) build(kind byte, cells [][]byte) {
	n.init(kind)
	start := len(n)
	slotsEnd := headerSize + slotSize*len(cells)
	for i, c := range cells {
		start -= len(c)
		if start < slotsEnd {
			corrupt("les cel·les no caben a la pàgina")
		}
		copy(n[start:], c)
		le.PutUint16(n[headerSize+slotSize*i:], uint16(start))
	}
	n.setCount(len(cells))
	n.setCellStart(start)
	n.setLive(len(n) - start)
}
