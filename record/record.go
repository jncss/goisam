// Package record codifica i descodifica registres: una llista de valors amb
// tipus, alguns dels quals poden ser NULL (nil).
//
// Format (little-endian):
//
//	versió    u16            versió de l'esquema amb què es va escriure
//	nuls      [ceil(n/8)]    bit i = 1 si el camp i és NULL
//	fixos     8 bytes per int64, uint64 i float64; 1 per bool
//	finals    u32 * v        on acaba cada camp variable dins de les dades
//	dades     bytes dels camps variables (string i bytes), seguits
//
// Un camp NULL ocupa igualment el seu lloc (a zero) a la zona fixa o a la taula
// de finals. Així la posició de qualsevol camp es calcula sense recórrer el
// registre.
package record

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/jncss/goisam/keyenc"
)

var (
	ErrCorrupt = errors.New("record: registre corrupte")
	ErrType    = errors.New("record: valor incorrecte")

	le = binary.LittleEndian
)

const versionSize = 2

// Type és el tipus d'un camp.
type Type struct {
	Name     string // només per als missatges d'error
	Kind     keyenc.Kind
	Nullable bool
}

// Layout és la disposició dels camps d'una versió d'un esquema.
type Layout struct {
	version  uint16
	types    []Type
	pos      []int // offset si és fix, posició a la taula de finals si és variable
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

// NewLayout calcula la disposició. Els Kind han de ser vàlids.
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

// Version retorna la versió d'esquema d'un registre.
func Version(rec []byte) (uint16, error) {
	if len(rec) < versionSize {
		return 0, fmt.Errorf("%w: fa %d bytes", ErrCorrupt, len(rec))
	}
	return le.Uint16(rec), nil
}

// Append afegeix a dst el registre amb aquests valors, un per camp.
func (l *Layout) Append(dst []byte, vals []any) ([]byte, error) {
	if len(vals) != len(l.types) {
		return dst, fmt.Errorf("%w: hi ha %d valors per a %d camps", ErrType, len(vals), len(l.types))
	}
	start := len(dst)
	dst = append(dst, make([]byte, l.dataPos)...)
	le.PutUint16(dst[start:], l.version)
	for i, v := range vals {
		t := l.types[i]
		if v == nil {
			if !t.Nullable {
				return dst[:start], fmt.Errorf("%w: el camp %q no admet NULL", ErrType, t.Name)
			}
			dst[start+versionSize+i/8] |= 1 << (i % 8)
		} else if n, ok := t.Kind.Normalize(v); ok {
			v = n
		} else {
			return dst[:start], fmt.Errorf("%w: el camp %q espera %s, rebut %T", ErrType, t.Name, t.Kind, v)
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

// Decode retorna tots els valors, que no comparteixen memòria amb rec.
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

// Get retorna el valor del camp i, que no comparteix memòria amb rec.
func (l *Layout) Get(rec []byte, i int) (any, error) {
	if v, err := Version(rec); err != nil {
		return nil, err
	} else if v != l.version {
		return nil, fmt.Errorf("%w: versió %d en lloc de %d", ErrCorrupt, v, l.version)
	}
	if len(rec) < l.dataPos {
		return nil, fmt.Errorf("%w: truncat a %d bytes", ErrCorrupt, len(rec))
	}
	t := l.types[i]
	if rec[versionSize+i/8]&(1<<(i%8)) != 0 {
		if !t.Nullable {
			return nil, fmt.Errorf("%w: NULL al camp %q", ErrCorrupt, t.Name)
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
		return nil, fmt.Errorf("%w: camp %q fora del registre", ErrCorrupt, t.Name)
	}
	if t.Kind == keyenc.String {
		return string(data[lo:hi]), nil
	}
	return append([]byte{}, data[lo:hi]...), nil
}
