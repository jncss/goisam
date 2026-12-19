package btree

import "github.com/jncss/goisam/pager"

// Un valor que no cap a la fulla es desa en una cadena de pàgines:
//
//	0  crc32c    u32   del pager
//	4  kind      u8    3 = overflow
//	5  reservat  [3]byte
//	8  next      u64   pàgina següent (0 = última)
//	16 dades
//
// Totes van plenes menys l'última. Les cadenes no es modifiquen mai: canviar
// un valor n'escriu una de nova i allibera l'antiga. Per això copiar o moure
// la cel·la d'una fulla no obliga a tocar-les.
const (
	kindOverflow = 3

	overflowHeader = 16
	// overflowRefSize: longitud total u32, primera pàgina u64.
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
		corrupt("valor d'overflow de %d bytes", total)
	}
	return overflowRef{int(total), pager.PageID(le.Uint64(b[4:]))}
}

// writeOverflow desa val en una cadena nova.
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

// walkOverflow crida f amb cada pàgina de la cadena i el tros de valor que
// conté. f pot alliberar la pàgina.
func (t *Tree) walkOverflow(ref overflowRef, f func(id pager.PageID, data []byte) error) error {
	id := ref.first
	for left := ref.total; left > 0; {
		b, err := t.r.Read(id)
		if err != nil {
			return err
		}
		if b[4] != kindOverflow {
			corrupt("pàgina %d: s'esperava una pàgina d'overflow", id)
		}
		data := b[overflowHeader:min(len(b), overflowHeader+left)]
		left -= len(data)
		next := pager.PageID(le.Uint64(b[8:]))
		if (next == 0) != (left == 0) {
			corrupt("pàgina %d: la cadena d'overflow no té la longitud esperada", id)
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
			out = data // una sola pàgina: no cal copiar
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

// value retorna el valor de la cel·la i d'una fulla, sigui on sigui.
func (t *Tree) value(leaf node, i int) ([]byte, error) {
	v, overflow := leaf.payload(i)
	if !overflow {
		return v, nil
	}
	return t.readOverflow(parseOverflowRef(v))
}
