package keyenc

import (
	"errors"
	"fmt"
)

// MaxKeySize is the maximum size of an encoded key. The limit keeps a high
// fan-out in the interior pages of the B+tree.
const MaxKeySize = 1024

var (
	ErrKeyTooLarge = errors.New("goisam: key too large")
	ErrType        = errors.New("goisam: wrong value type")
	ErrTooManyVals = errors.New("goisam: more values than fields in the key")
)

// Kind is the type of a key field.
type Kind uint8

const (
	Int64 Kind = iota + 1
	Uint64
	Float64
	String
	Bytes
	Bool
)

func (k Kind) String() string {
	switch k {
	case Int64:
		return "int64"
	case Uint64:
		return "uint64"
	case Float64:
		return "float64"
	case String:
		return "string"
	case Bytes:
		return "bytes"
	case Bool:
		return "bool"
	}
	return fmt.Sprintf("kind(%d)", uint8(k))
}

// Field describes one part of a composite key.
type Field struct {
	Name string
	Kind Kind
	Desc bool // descending order

	// Nullable accepts the nil value (NULL). Each value then has a marker byte in
	// front, and NULL sorts before any other value (after, if Desc).
	Nullable bool

	// Text makes a String field be encoded after simplifying it with Fold, so that
	// case and accents are ignored. Decode returns the simplified text.
	Text bool
}

// Markers of Nullable fields (complemented if Desc).
const (
	markNull  = 0x00
	markValue = 0x01
)

// Spec describes a composite key: an ordered list of fields.
type Spec []Field

// Encode appends to dst the encoding of vals according to the spec. There can
// be fewer values than fields: the result is then a key prefix, useful for Seek
// and for scans by prefix.
//
// Types accepted for each Kind:
//
//	Int64:   int, int8..int64
//	Uint64:  uint, uint8..uint64
//	Float64: float32, float64
//	String:  string
//	Bytes:   []byte
//	Bool:    bool
//
// Nullable fields also accept nil.
func (s Spec) Encode(dst []byte, vals ...any) ([]byte, error) {
	out, err := s.EncodeSearch(dst, vals...)
	if err == nil && len(out)-len(dst) > MaxKeySize {
		return dst, ErrKeyTooLarge
	}
	return out, err
}

// EncodeSearch is like Encode, but without a size limit: the key is only used
// to search. So a value that is too long to be stored is not an error: it is
// just not found.
func (s Spec) EncodeSearch(dst []byte, vals ...any) ([]byte, error) {
	if len(vals) > len(s) {
		return dst, ErrTooManyVals
	}
	start := len(dst)
	for i, v := range vals {
		f := s[i]
		var ok bool
		dst, ok = appendValue(dst, f, v)
		if !ok {
			return dst[:start], fmt.Errorf("%w: field %q expects %s, got %T",
				ErrType, f.Name, f.Kind, v)
		}
	}
	return dst, nil
}

// EncodePrefix is like EncodeSearch, but the last value is only the beginning
// of a String field: the result is a prefix of the keys that start with it, and
// only of those. With "" it is a prefix of all the keys without NULL in that
// field.
func (s Spec) EncodePrefix(dst []byte, vals ...any) ([]byte, error) {
	if n := len(vals); n > len(s) {
		return dst, ErrTooManyVals
	} else if n == 0 || s[n-1].Kind != String || vals[n-1] == nil {
		return dst, fmt.Errorf("%w: a prefix must be the beginning of a string field", ErrType)
	}
	dst, err := s.EncodeSearch(dst, vals...)
	if err != nil {
		return dst, err
	}
	return dst[:len(dst)-2], nil // without the terminator
}

// Decode decodes a key (complete or a prefix) into its values. It returns
// int64, uint64, float64, string, []byte or bool depending on the Kind.
func (s Spec) Decode(key []byte) ([]any, error) {
	var out []any
	rest := key
	for i := 0; len(rest) > 0; i++ {
		if i >= len(s) {
			return nil, ErrCorrupt
		}
		var (
			v   any
			err error
		)
		if v, rest, err = consumeValue(rest, s[i]); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// PrefixLen returns how many bytes of key are taken by the fields of s. The
// rest can be anything, like the primary key at the end of an index entry.
func (s Spec) PrefixLen(key []byte) (int, error) {
	rest := key
	for _, f := range s {
		var err error
		if _, rest, err = consumeValue(rest, f); err != nil {
			return 0, err
		}
	}
	return len(key) - len(rest), nil
}

func consumeValue(src []byte, f Field) (any, []byte, error) {
	if f.Nullable {
		if len(src) == 0 {
			return nil, src, ErrShortKey
		}
		mark := src[0]
		if f.Desc {
			mark = ^mark
		}
		src = src[1:]
		switch mark {
		case markNull:
			return nil, src, nil
		case markValue:
		default:
			return nil, src, ErrCorrupt
		}
	}
	switch f.Kind {
	case Int64:
		return wrap(ConsumeInt64(src, f.Desc))
	case Uint64:
		return wrap(ConsumeUint64(src, f.Desc))
	case Float64:
		return wrap(ConsumeFloat64(src, f.Desc))
	case String:
		return wrap(ConsumeString(src, f.Desc))
	case Bytes:
		return wrap(ConsumeBytes(src, f.Desc))
	case Bool:
		return wrap(ConsumeBool(src, f.Desc))
	}
	return nil, src, fmt.Errorf("goisam: unknown Kind in field %q", f.Name)
}

func wrap[T any](v T, rest []byte, err error) (any, []byte, error) {
	return v, rest, err
}

// Normalize converts v to the canonical type of k (int64, uint64, float64,
// string, []byte or bool). It returns false if the type is not one accepted by
// Encode.
func Normalize(k Kind, v any) (any, bool) {
	switch k {
	case Int64:
		switch x := v.(type) {
		case int:
			return int64(x), true
		case int8:
			return int64(x), true
		case int16:
			return int64(x), true
		case int32:
			return int64(x), true
		case int64:
			return x, true
		}
	case Uint64:
		switch x := v.(type) {
		case uint:
			return uint64(x), true
		case uint8:
			return uint64(x), true
		case uint16:
			return uint64(x), true
		case uint32:
			return uint64(x), true
		case uint64:
			return x, true
		}
	case Float64:
		switch x := v.(type) {
		case float32:
			return float64(x), true
		case float64:
			return x, true
		}
	case String:
		x, ok := v.(string)
		return x, ok
	case Bytes:
		x, ok := v.([]byte)
		return x, ok
	case Bool:
		x, ok := v.(bool)
		return x, ok
	}
	return nil, false
}

func appendValue(dst []byte, f Field, v any) ([]byte, bool) {
	if v == nil && !f.Nullable {
		return dst, false
	}
	if f.Nullable {
		mark := byte(markValue)
		if v == nil {
			mark = markNull
		}
		if f.Desc {
			mark = ^mark
		}
		dst = append(dst, mark)
		if v == nil {
			return dst, true
		}
	}
	v, ok := Normalize(f.Kind, v)
	if !ok {
		return dst, false
	}
	switch x := v.(type) {
	case int64:
		return AppendInt64(dst, x, f.Desc), true
	case uint64:
		return AppendUint64(dst, x, f.Desc), true
	case float64:
		return AppendFloat64(dst, x, f.Desc), true
	case string:
		if f.Text {
			x = Fold(x)
		}
		return AppendString(dst, x, f.Desc), true
	case []byte:
		return AppendBytes(dst, x, f.Desc), true
	case bool:
		return AppendBool(dst, x, f.Desc), true
	}
	return dst, false
}
