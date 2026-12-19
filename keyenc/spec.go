package keyenc

import (
	"errors"
	"fmt"
)

// MaxKeySize és la mida màxima d'una clau codificada. Acotar-la permet
// tenir un fan-out alt a les pàgines interiors del B+tree.
const MaxKeySize = 1024

var (
	ErrKeyTooLarge = errors.New("keyenc: clau massa gran")
	ErrType        = errors.New("keyenc: tipus de valor incorrecte")
	ErrTooManyVals = errors.New("keyenc: més valors que camps a la clau")
)

// Kind és el tipus d'un camp de clau.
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

// Field descriu una part d'una clau composta.
type Field struct {
	Name string
	Kind Kind
	Desc bool // ordre descendent
}

// Spec descriu una clau composta: una llista ordenada de camps.
type Spec []Field

// Encode afegeix a dst la codificació de vals segons l'especificació.
// Es poden passar menys valors que camps: el resultat és llavors un prefix
// de clau, útil per a Seek i per a recorreguts per prefix.
//
// Tipus acceptats per cada Kind:
//
//	Int64:   int, int8..int64
//	Uint64:  uint, uint8..uint64
//	Float64: float32, float64
//	String:  string
//	Bytes:   []byte
//	Bool:    bool
func (s Spec) Encode(dst []byte, vals ...any) ([]byte, error) {
	if len(vals) > len(s) {
		return dst, ErrTooManyVals
	}
	start := len(dst)
	for i, v := range vals {
		f := s[i]
		var ok bool
		dst, ok = appendValue(dst, f, v)
		if !ok {
			return dst[:start], fmt.Errorf("%w: camp %q espera %s, rebut %T",
				ErrType, f.Name, f.Kind, v)
		}
	}
	if len(dst)-start > MaxKeySize {
		return dst[:start], ErrKeyTooLarge
	}
	return dst, nil
}

// Decode descodifica una clau (completa o prefix) en els seus valors.
// Retorna int64, uint64, float64, string, []byte o bool segons el Kind.
func (s Spec) Decode(key []byte) ([]any, error) {
	var out []any
	rest := key
	for i := 0; len(rest) > 0; i++ {
		if i >= len(s) {
			return nil, ErrCorrupt
		}
		f := s[i]
		var (
			v   any
			err error
		)
		switch f.Kind {
		case Int64:
			v, rest, err = wrap(ConsumeInt64(rest, f.Desc))
		case Uint64:
			v, rest, err = wrap(ConsumeUint64(rest, f.Desc))
		case Float64:
			v, rest, err = wrap(ConsumeFloat64(rest, f.Desc))
		case String:
			v, rest, err = wrap(ConsumeString(rest, f.Desc))
		case Bytes:
			v, rest, err = wrap(ConsumeBytes(rest, f.Desc))
		case Bool:
			v, rest, err = wrap(ConsumeBool(rest, f.Desc))
		default:
			return nil, fmt.Errorf("keyenc: Kind desconegut al camp %q", f.Name)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func wrap[T any](v T, rest []byte, err error) (any, []byte, error) {
	return v, rest, err
}

func appendValue(dst []byte, f Field, v any) ([]byte, bool) {
	switch f.Kind {
	case Int64:
		switch x := v.(type) {
		case int:
			return AppendInt64(dst, int64(x), f.Desc), true
		case int8:
			return AppendInt64(dst, int64(x), f.Desc), true
		case int16:
			return AppendInt64(dst, int64(x), f.Desc), true
		case int32:
			return AppendInt64(dst, int64(x), f.Desc), true
		case int64:
			return AppendInt64(dst, x, f.Desc), true
		}
	case Uint64:
		switch x := v.(type) {
		case uint:
			return AppendUint64(dst, uint64(x), f.Desc), true
		case uint8:
			return AppendUint64(dst, uint64(x), f.Desc), true
		case uint16:
			return AppendUint64(dst, uint64(x), f.Desc), true
		case uint32:
			return AppendUint64(dst, uint64(x), f.Desc), true
		case uint64:
			return AppendUint64(dst, x, f.Desc), true
		}
	case Float64:
		switch x := v.(type) {
		case float32:
			return AppendFloat64(dst, float64(x), f.Desc), true
		case float64:
			return AppendFloat64(dst, x, f.Desc), true
		}
	case String:
		if x, ok := v.(string); ok {
			return AppendString(dst, x, f.Desc), true
		}
	case Bytes:
		if x, ok := v.([]byte); ok {
			return AppendBytes(dst, x, f.Desc), true
		}
	case Bool:
		if x, ok := v.(bool); ok {
			return AppendBool(dst, x, f.Desc), true
		}
	}
	return dst, false
}
