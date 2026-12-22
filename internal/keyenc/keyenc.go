// Package keyenc encodes values into bytes that can be compared with
// bytes.Compare while keeping the natural order of the values.
//
// All encodings are prefix-free: no encoded value is a prefix of another
// encoded value of the same type. Because of that:
//   - they can be concatenated into composite keys without extra separators;
//   - descending order is just the complement of the bytes (^b).
package keyenc

import (
	"encoding/binary"
	"math"

	"github.com/jncss/goisam/internal/damage"
)

var (
	// ErrShortKey means that the key ends too early while decoding.
	ErrShortKey = damage.New("goisam: truncated key")
	// ErrCorrupt means that a sequence of bytes cannot be valid.
	ErrCorrupt = damage.New("goisam: corrupt key")
)

const (
	signBit      = uint64(1) << 63
	canonicalNaN = uint64(0x7FF8000000000000)

	// Markers for bytes and strings: 0x00 is escaped as 0x00 0xFF, and the string
	// ends with 0x00 0x01. That way "a" < "a\x00" < "ab".
	escZero = 0xFF
	termEnd = 0x01
)

func flip(b []byte) {
	for i := range b {
		b[i] = ^b[i]
	}
}

// ---- uint64 / int64 ----

// AppendUint64 appends v to dst in big-endian order.
func AppendUint64(dst []byte, v uint64, desc bool) []byte {
	if desc {
		v = ^v
	}
	return binary.BigEndian.AppendUint64(dst, v)
}

// ConsumeUint64 reads a uint64 from the start of src.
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

// AppendInt64 flips the sign bit so that negative numbers sort first.
func AppendInt64(dst []byte, v int64, desc bool) []byte {
	return AppendUint64(dst, uint64(v)^signBit, desc)
}

// ConsumeInt64 reads an int64 from the start of src.
func ConsumeInt64(src []byte, desc bool) (int64, []byte, error) {
	u, rest, err := ConsumeUint64(src, desc)
	if err != nil {
		return 0, src, err
	}
	return int64(u ^ signBit), rest, nil
}

// ---- float64 ----

// AppendFloat64 uses the usual IEEE transformation: if the sign is negative,
// all the bits are flipped; otherwise, only the sign bit. -0 is encoded like
// +0. All NaNs are encoded the same and sort after +Inf.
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

// ConsumeFloat64 reads a float64 from the start of src.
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

// AppendBool encodes false < true.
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

// ConsumeBool reads a bool from the start of src.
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

// AppendBytes appends v with its zeros escaped and a terminator.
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

// AppendString is AppendBytes for strings.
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

// ConsumeBytes reads a bytes value from the start of src. The result is a new
// copy (it shares no memory with src).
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

// ConsumeString reads a string from the start of src.
func ConsumeString(src []byte, desc bool) (string, []byte, error) {
	b, rest, err := ConsumeBytes(src, desc)
	if err != nil {
		return "", src, err
	}
	return string(b), rest, nil
}

// PrefixEnd returns the smallest key that is strictly greater than all the keys
// starting with prefix. It is the exclusive upper bound of a scan by prefix. It
// returns nil if there is none (an empty prefix, or all 0xFF), which means "no
// limit".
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
