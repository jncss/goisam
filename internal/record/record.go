// Package record encodes and decodes records: a list of typed values, some of
// which can be NULL (nil).
//
// Format (little-endian):
//
//	version   u16            version of the schema it was written with
//	nulls     [ceil(n/8)]    bit i = 1 if field i is NULL
//	fixed     8 bytes per int64, uint64 and float64; 1 per bool
//	ends      u32 * v        where each variable field ends within the data
//	data      bytes of the variable fields (string and bytes), one after another
//
// A NULL field still takes its place (zeroed) in the fixed area or in the table
// of ends. That way the position of any field is computed without walking the
// record.
package record

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/jncss/goisam/internal/damage"
	"github.com/jncss/goisam/internal/keyenc"
)

var (
	ErrCorrupt = damage.New("goisam: corrupt record")
	ErrType    = errors.New("goisam: wrong value")

	le = binary.LittleEndian
)

const versionSize = 2

// Type is the type of a field.
type Type struct {
	Name     string // only for error messages
	Kind     keyenc.Kind
	Nullable bool
}

// Layout is the arrangement of the fields in one version of a schema.
type Layout struct {
	version  uint16
	types    []Type
	pos      []int // offset if it is fixed, position in the table of ends if it is variable
	fixedEnd int
	dataPos  int
}

func fixedSize(k keyenc.Kind) int {
	switch k {
	case keyenc.Int64, keyenc.Uint64, keyenc.Float64:
		return 8
	case keyenc.Bool:
		return 1
	}
	return 0
}

// NewLayout computes the layout. The Kinds must be valid.
func NewLayout(version uint16, types []Type) *Layout {
	l := &Layout{version: version, types: types, pos: make([]int, len(types))}
	off, vars := versionSize+(len(types)+7)/8, 0
	for i, t := range types {
		if n := fixedSize(t.Kind); n > 0 {
			l.pos[i] = off
			off += n
		} else {
			l.pos[i] = vars
			vars++
		}
	}
	l.fixedEnd = off
	l.dataPos = off + 4*vars
	return l
}

// Version returns the schema version of a record.
func Version(rec []byte) (uint16, error) {
	if len(rec) < versionSize {
		return 0, fmt.Errorf("%w: it is %d bytes long", ErrCorrupt, len(rec))
	}
	return le.Uint16(rec), nil
}

// Append appends to dst the record with these values, one per field.
func (l *Layout) Append(dst []byte, vals []any) ([]byte, error) {
	if len(vals) != len(l.types) {
		return dst, fmt.Errorf("%w: there are %d values for %d fields", ErrType, len(vals), len(l.types))
	}
	start := len(dst)
	dst = append(dst, make([]byte, l.dataPos)...)
	le.PutUint16(dst[start:], l.version)
	for i, v := range vals {
		t := l.types[i]
		if v == nil {
			if !t.Nullable {
				return dst[:start], fmt.Errorf("%w: field %q does not accept NULL", ErrType, t.Name)
			}
			dst[start+versionSize+i/8] |= 1 << (i % 8)
		} else if n, ok := keyenc.Normalize(t.Kind, v); ok {
			v = n
		} else {
			return dst[:start], fmt.Errorf("%w: field %q expects %s, got %T", ErrType, t.Name, t.Kind, v)
		}
		p := start + l.pos[i]
		switch x := v.(type) {
		case int64:
			le.PutUint64(dst[p:], uint64(x))
		case uint64:
			le.PutUint64(dst[p:], x)
		case float64:
			le.PutUint64(dst[p:], math.Float64bits(x))
		case bool:
			if x {
				dst[p] = 1
			}
		case string:
			dst = append(dst, x...)
		case []byte:
			dst = append(dst, x...)
		}
		if fixedSize(t.Kind) == 0 {
			le.PutUint32(dst[start+l.fixedEnd+4*l.pos[i]:], uint32(len(dst)-start-l.dataPos))
		}
	}
	return dst, nil
}

// Decode returns all the values, which share no memory with rec.
func (l *Layout) Decode(rec []byte) ([]any, error) {
	vals := make([]any, len(l.types))
	for i := range vals {
		var err error
		if vals[i], err = l.Get(rec, i); err != nil {
			return nil, err
		}
	}
	return vals, nil
}

// Get returns the value of field i, which shares no memory with rec.
func (l *Layout) Get(rec []byte, i int) (any, error) {
	if v, err := Version(rec); err != nil {
		return nil, err
	} else if v != l.version {
		return nil, fmt.Errorf("%w: version %d instead of %d", ErrCorrupt, v, l.version)
	}
	if len(rec) < l.dataPos {
		return nil, fmt.Errorf("%w: truncated to %d bytes", ErrCorrupt, len(rec))
	}
	t := l.types[i]
	if rec[versionSize+i/8]&(1<<(i%8)) != 0 {
		if !t.Nullable {
			return nil, fmt.Errorf("%w: NULL in field %q", ErrCorrupt, t.Name)
		}
		return nil, nil
	}
	p := l.pos[i]
	switch t.Kind {
	case keyenc.Int64:
		return int64(le.Uint64(rec[p:])), nil
	case keyenc.Uint64:
		return le.Uint64(rec[p:]), nil
	case keyenc.Float64:
		return math.Float64frombits(le.Uint64(rec[p:])), nil
	case keyenc.Bool:
		return rec[p] != 0, nil
	}
	ends, data := rec[l.fixedEnd:l.dataPos], rec[l.dataPos:]
	lo, hi := uint32(0), le.Uint32(ends[4*p:])
	if p > 0 {
		lo = le.Uint32(ends[4*(p-1):])
	}
	if lo > hi || uint64(hi) > uint64(len(data)) {
		return nil, fmt.Errorf("%w: field %q is outside the record", ErrCorrupt, t.Name)
	}
	if t.Kind == keyenc.String {
		return string(data[lo:hi]), nil
	}
	return append([]byte{}, data[lo:hi]...), nil
}
