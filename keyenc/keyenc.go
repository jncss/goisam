// Package keyenc codifica valors en bytes que es poden comparar amb
// bytes.Compare mantenint l'ordre natural dels valors.
//
// Totes les codificacions són "prefix-free": cap valor codificat és prefix
// d'un altre valor codificat del mateix tipus. Gràcies a això:
//   - es poden concatenar per formar claus compostes sense separadors extra;
//   - l'ordre descendent s'obté simplement complementant els bytes (^b).
package keyenc

import (
	"encoding/binary"
	"errors"
	"math"
)

var (
	// ErrShortKey indica que la clau s'acaba abans d'hora en descodificar.
	ErrShortKey = errors.New("keyenc: clau truncada")
	// ErrCorrupt indica una seqüència de bytes que no pot ser vàlida.
	ErrCorrupt = errors.New("keyenc: clau corrompuda")
)

const (
	signBit      = uint64(1) << 63
	canonicalNaN = uint64(0x7FF8000000000000)

	// Marcadors per a bytes/strings: 0x00 s'escapa com 0x00 0xFF i la
	// cadena acaba amb 0x00 0x01. Així "a" < "a\x00" < "ab".
	escZero = 0xFF
	termEnd = 0x01
)

func flip(b []byte) {
	for i := range b {
		b[i] = ^b[i]
	}
}

// ---- uint64 / int64 ----

// AppendUint64 afegeix v a dst en big-endian.
func AppendUint64(dst []byte, v uint64, desc bool) []byte {
	if desc {
		v = ^v
	}
	return binary.BigEndian.AppendUint64(dst, v)
}

// ConsumeUint64 llegeix un uint64 del principi de src.
func ConsumeUint64(src []byte, desc bool) (uint64, []byte, error) {
	if len(src) < 8 {
		return 0, src, ErrShortKey
	}
	v := binary.BigEndian.Uint64(src)
	if desc {
		v = ^v
	}
	return v, src[8:], nil
}

// AppendInt64 inverteix el bit de signe perquè els negatius ordenin abans.
func AppendInt64(dst []byte, v int64, desc bool) []byte {
	return AppendUint64(dst, uint64(v)^signBit, desc)
}

// ConsumeInt64 llegeix un int64 del principi de src.
func ConsumeInt64(src []byte, desc bool) (int64, []byte, error) {
	u, rest, err := ConsumeUint64(src, desc)
	if err != nil {
		return 0, src, err
	}
	return int64(u ^ signBit), rest, nil
}

// ---- float64 ----

// AppendFloat64 usa la transformació IEEE habitual: si el signe és negatiu
// s'inverteixen tots els bits; si no, només el bit de signe.
// -0 es codifica igual que +0. Tots els NaN es codifiquen igual i ordenen
// després de +Inf.
func AppendFloat64(dst []byte, v float64, desc bool) []byte {
	var bits uint64
	switch {
	case v != v:
		bits = canonicalNaN
	case v == 0:
		bits = 0
	default:
		bits = math.Float64bits(v)
	}
	if bits&signBit != 0 {
		bits = ^bits
	} else {
		bits |= signBit
	}
	return AppendUint64(dst, bits, desc)
}

// ConsumeFloat64 llegeix un float64 del principi de src.
func ConsumeFloat64(src []byte, desc bool) (float64, []byte, error) {
	bits, rest, err := ConsumeUint64(src, desc)
	if err != nil {
		return 0, src, err
	}
	if bits&signBit != 0 {
		bits &^= signBit
	} else {
		bits = ^bits
	}
	return math.Float64frombits(bits), rest, nil
}

// ---- bool ----

// AppendBool codifica false < true.
func AppendBool(dst []byte, v bool, desc bool) []byte {
	var b byte
	if v {
		b = 1
	}
	if desc {
		b = ^b
	}
	return append(dst, b)
}

// ConsumeBool llegeix un bool del principi de src.
func ConsumeBool(src []byte, desc bool) (bool, []byte, error) {
	if len(src) < 1 {
		return false, src, ErrShortKey
	}
	b := src[0]
	if desc {
		b = ^b
	}
	switch b {
	case 0:
		return false, src[1:], nil
	case 1:
		return true, src[1:], nil
	}
	return false, src, ErrCorrupt
}

// ---- bytes / string ----

// AppendBytes afegeix v amb escapament de zeros i terminador.
func AppendBytes(dst []byte, v []byte, desc bool) []byte {
	start := len(dst)
	for _, c := range v {
		if c == 0x00 {
			dst = append(dst, 0x00, escZero)
		} else {
			dst = append(dst, c)
		}
	}
	dst = append(dst, 0x00, termEnd)
	if desc {
		flip(dst[start:])
	}
	return dst
}

// AppendString és AppendBytes per a strings.
func AppendString(dst []byte, v string, desc bool) []byte {
	start := len(dst)
	for i := 0; i < len(v); i++ {
		if v[i] == 0x00 {
			dst = append(dst, 0x00, escZero)
		} else {
			dst = append(dst, v[i])
		}
	}
	dst = append(dst, 0x00, termEnd)
	if desc {
		flip(dst[start:])
	}
	return dst
}

// ConsumeBytes llegeix un valor de bytes del principi de src. El resultat
// és una còpia nova (no comparteix memòria amb src).
func ConsumeBytes(src []byte, desc bool) ([]byte, []byte, error) {
	at := func(i int) byte {
		if desc {
			return ^src[i]
		}
		return src[i]
	}
	out := make([]byte, 0, 16)
	for i := 0; ; {
		if i >= len(src) {
			return nil, src, ErrShortKey
		}
		c := at(i)
		if c != 0x00 {
			out = append(out, c)
			i++
			continue
		}
		if i+1 >= len(src) {
			return nil, src, ErrShortKey
		}
		switch at(i + 1) {
		case termEnd:
			return out, src[i+2:], nil
		case escZero:
			out = append(out, 0x00)
			i += 2
		default:
			return nil, src, ErrCorrupt
		}
	}
}

// ConsumeString llegeix un string del principi de src.
func ConsumeString(src []byte, desc bool) (string, []byte, error) {
	b, rest, err := ConsumeBytes(src, desc)
	if err != nil {
		return "", src, err
	}
	return string(b), rest, nil
}

// PrefixEnd retorna la clau més petita que és estrictament major que totes
// les claus que comencen per prefix. Serveix com a límit superior exclusiu
// en un recorregut per prefix. Retorna nil si no existeix (prefix buit o
// tot 0xFF), que s'ha d'interpretar com "sense límit".
func PrefixEnd(prefix []byte) []byte {
	for i := len(prefix) - 1; i >= 0; i-- {
		if prefix[i] != 0xFF {
			end := make([]byte, i+1)
			copy(end, prefix[:i+1])
			end[i]++
			return end
		}
	}
	return nil
}
