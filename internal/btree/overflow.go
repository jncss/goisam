package btree

import "github.com/jncss/goisam/internal/pager"

// A value that does not fit in the leaf is stored in a chain of pages:
//
//	0  crc32c    u32   owned by the pager
//	4  kind      u8    3 = overflow
//	5  reserved  [3]byte
//	8  next      u64   next page (0 = last)
//	16 data
//
// All of them are full except the last one. Chains are never modified: changing
// a value writes a new one and frees the old one. That is why copying or moving
// the cell of a leaf does not require touching them.
const (
	kindOverflow = 3

	overflowHeader = 16
	// overflowRefSize: total length u32, first page u64.
	overflowRefSize = 12
)

type overflowRef struct {
	total int
	first pager.PageID
}

func appendOverflowRef(dst []byte, r overflowRef) []byte {
	dst = le.AppendUint32(dst, uint32(r.total))
	return le.AppendUint64(dst, uint64(r.first))
}

func parseOverflowRef(b []byte) overflowRef {
	total := le.Uint32(b)
	if total == 0 || total > MaxValue {
		corrupt("overflow value of %d bytes", total)
	}
	return overflowRef{int(total), pager.PageID(le.Uint64(b[4:]))}
}

// writeOverflow stores val in a new chain.
func (t *Tree) writeOverflow(val []byte) (overflowRef, error) {
	ref := overflowRef{total: len(val)}
	id, buf, err := t.w.Alloc()
	if err != nil {
		return ref, err
	}
	ref.first = id
	for {
		buf[4] = kindOverflow
		val = val[copy(buf[overflowHeader:], val):]
		if len(val) == 0 {
			return ref, nil
		}
		id, next, err := t.w.Alloc()
		if err != nil {
			return ref, err
		}
		le.PutUint64(buf[8:], uint64(id))
		buf = next
	}
}

// walkOverflow calls f with each page of the chain and the piece of the value
// that it holds. f can free the page.
func (t *Tree) walkOverflow(ref overflowRef, f func(id pager.PageID, data []byte) error) error {
	id := ref.first
	for left := ref.total; left > 0; {
		b, err := t.r.Read(id)
		if err != nil {
			return err
		}
		if b[4] != kindOverflow {
			corrupt("page %d: an overflow page was expected", id)
		}
		data := b[overflowHeader:min(len(b), overflowHeader+left)]
		left -= len(data)
		next := pager.PageID(le.Uint64(b[8:]))
		if (next == 0) != (left == 0) {
			corrupt("page %d: the overflow chain does not have the expected length", id)
		}
		if err := f(id, data); err != nil {
			return err
		}
		id = next
	}
	return nil
}

func (t *Tree) readOverflow(ref overflowRef) ([]byte, error) {
	var out []byte
	err := t.walkOverflow(ref, func(_ pager.PageID, data []byte) error {
		if len(data) == ref.total {
			out = data // a single page: no need to copy
			return nil
		}
		if out == nil {
			out = make([]byte, 0, ref.total)
		}
		out = append(out, data...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (t *Tree) freeOverflow(ref overflowRef) error {
	return t.walkOverflow(ref, func(id pager.PageID, _ []byte) error { return t.w.Free(id) })
}

// value returns the value of cell i of a leaf, wherever it is.
func (t *Tree) value(leaf node, i int) ([]byte, error) {
	v, overflow := leaf.payload(i)
	if !overflow {
		return v, nil
	}
	return t.readOverflow(parseOverflowRef(v))
}
