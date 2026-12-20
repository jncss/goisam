package btree

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/jncss/goisam/internal/pager"
)

const (
	kindLeaf     = 1
	kindInterior = 2

	headerSize = 16
	slotSize   = 2

	leafCellHeader     = 4  // klen u16, vlen u16
	interiorCellHeader = 10 // child u64, klen u16

	// overflowBit, in the vlen field, marks that the cell does not hold the value
	// but an overflowRef.
	overflowBit = 0x8000
)

var le = binary.LittleEndian

// corruption is the value of the internal panic when a page has an impossible
// structure. The public functions recover it and return it as ErrCorrupt; any
// other panic is a programming error and propagates.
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

// node is a slotted page. See its format in the package documentation.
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

// capacity is the number of bytes available for slots and cells.
func (n node) capacity() int { return len(n) - headerSize }

// size is the number of bytes of the capacity really in use (without
// fragmentation).
func (n node) size() int { return slotSize*n.count() + n.live() }

func (n node) slotsEnd() int { return headerSize + slotSize*n.count() }

// minCount is the minimum number of cells of a well-formed node.
func (n node) minCount() int {
	if n.isLeaf() {
		return 1
	}
	return 2
}

// validate checks the header in O(1). The cells are checked as they are
// accessed.
func (n node) validate(id pager.PageID) {
	if n.kind() != kindLeaf && n.kind() != kindInterior {
		corrupt("page %d: unknown kind %d", id, n.kind())
	}
	if n.count() < n.minCount() {
		corrupt("page %d: it only has %d cells", id, n.count())
	}
	cs := n.cellStart()
	if cs < n.slotsEnd() || cs > len(n) || n.live() > len(n)-cs {
		corrupt("page %d: inconsistent header", id)
	}
	if !n.isLeaf() && len(n.key(0)) != 0 {
		corrupt("page %d: the first key of an interior node must be empty", id)
	}
}

func (n node) cellOffset(i int) int { return int(le.Uint16(n[headerSize+slotSize*i:])) }

// cell returns the raw bytes of cell i.
func (n node) cell(i int) []byte {
	off := n.cellOffset(i)
	hdr := interiorCellHeader
	if n.isLeaf() {
		hdr = leafCellHeader
	}
	if off < n.slotsEnd() || off+hdr > len(n) {
		corrupt("cell %d is outside the page", i)
	}
	size := hdr
	if n.isLeaf() {
		vlen := int(le.Uint16(n[off+2:]))
		if vlen&overflowBit != 0 {
			if vlen &^= overflowBit; vlen != overflowRefSize {
				corrupt("cell %d: overflow reference of %d bytes", i, vlen)
			}
		}
		size += int(le.Uint16(n[off:])) + vlen
	} else {
		size += int(le.Uint16(n[off+8:]))
	}
	if off+size > len(n) {
		corrupt("cell %d is outside the page", i)
	}
	return n[off : off+size : off+size]
}

func (n node) key(i int) []byte {
	if n.isLeaf() {
		return leafCellKey(n.cell(i))
	}
	return n.cell(i)[interiorCellHeader:]
}

// payload returns the value of the cell or, if overflow is true, the reference
// to the chain where it is.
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

// lowerBound returns the first index with a key >= key, and whether it is
// equal.
func (n node) lowerBound(key []byte) (int, bool) {
	// Searches spend most of their time here. It is n.key(mid), but looking only
	// at the key of the cell: whoever uses the rest checks it.
	hdr, slotsEnd := interiorCellHeader, n.slotsEnd()
	if n.isLeaf() {
		hdr = leafCellHeader
	}
	lo, hi := 0, n.count()
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		start := n.cellOffset(mid) + hdr
		if start < slotsEnd+hdr || start > len(n) {
			corrupt("cell %d is outside the page", mid)
		}
		klen := start - 2 // in an interior cell, the length is just before the key
		if hdr == leafCellHeader {
			klen = start - leafCellHeader
		}
		end := start + int(le.Uint16(n[klen:]))
		if end > len(n) {
			corrupt("cell %d is outside the page", mid)
		}
		switch c := bytes.Compare(n[start:end], key); {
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

// childIndex returns the child of an interior node that covers key: the last
// one with a separator <= key. The first separator is empty, that is,
// -infinity.
func (n node) childIndex(key []byte) int {
	i, exact := n.lowerBound(key)
	if exact {
		return i
	}
	return i - 1
}

// insert puts the cell at position i, compacting if needed. It returns false,
// without touching anything, if it does not fit.
func (n node) insert(i int, cell, scratch []byte) bool {
	if n.size()+slotSize+len(cell) > n.capacity() {
		return false
	}
	if n.cellStart()-n.slotsEnd() < slotSize+len(cell) {
		n.compact(scratch)
	}
	start := n.cellStart() - len(cell)
	if start < n.slotsEnd()+slotSize {
		corrupt("inconsistent free space")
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

// remove removes cell i. The space is recovered in the next compaction.
func (n node) remove(i int) {
	size := len(n.cell(i))
	if size > n.live() {
		corrupt("inconsistent live byte counter")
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

// cells appends all the cells to dst (aliases of the page).
func (n node) cells(dst [][]byte) [][]byte {
	for i := range n.count() {
		dst = append(dst, n.cell(i))
	}
	return dst
}

// build rewrites the whole page. The cells cannot be aliases of n.
func (n node) build(kind byte, cells [][]byte) {
	n.init(kind)
	start := len(n)
	slotsEnd := headerSize + slotSize*len(cells)
	for i, c := range cells {
		start -= len(c)
		if start < slotsEnd {
			corrupt("the cells do not fit in the page")
		}
		copy(n[start:], c)
		le.PutUint16(n[headerSize+slotSize*i:], uint16(start))
	}
	n.setCount(len(cells))
	n.setCellStart(start)
	n.setLive(len(n) - start)
}
