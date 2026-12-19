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

	// Nullable admet el valor nil (NULL). Cada valor porta llavors un byte de
	// marca al davant, i NULL ordena abans que qualsevol altre valor (després,
	// si Desc).
	Nullable bool

	// Text fa que un camp String es codifiqui simplificat amb Fold, i que no
	// distingeixi majúscules ni accents. Decode retorna el text simplificat.
	Text bool
}

// Marques dels camps Nullable (complementades si Desc).
const (
	markNull  = 0x00
	markValue = 0x01
)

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
//
// Els camps Nullable accepten també nil.
func (s Spec) Encode(dst []byte, vals ...any) ([]byte, error) {
	out, err := s.EncodeSearch(dst, vals...)
	if err == nil && len(out)-len(dst) > MaxKeySize {
		return dst, ErrKeyTooLarge
	}
	return out, err
}

// EncodeSearch és com Encode, però sense límit de mida: la clau només serveix per
// cercar. Així, un valor massa llarg per desar-lo no és cap error: no hi és, i prou.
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
			return dst[:start], fmt.Errorf("%w: camp %q espera %s, rebut %T",
				ErrType, f.Name, f.Kind, v)
		}
	}
	return dst, nil
}

// EncodePrefix és com EncodeSearch, però l'últim valor és només el començament d'un camp
// String: el resultat és prefix de les claus que hi comencen, i només d'aquestes.
// Amb "" ho és de totes les que no tenen NULL en aquest camp.
func (s Spec) EncodePrefix(dst []byte, vals ...any) ([]byte, error) {
	if n := len(vals); n > len(s) {
		return dst, ErrTooManyVals
	} else if n == 0 || s[n-1].Kind != String || vals[n-1] == nil {
		return dst, fmt.Errorf("%w: un prefix ha de ser el començament d'un camp string", ErrType)
	}
	dst, err := s.EncodeSearch(dst, vals...)
	if err != nil {
		return dst, err
	}
	return dst[:len(dst)-2], nil // sense el terminador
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

// PrefixLen retorna quants bytes de key ocupen els camps de s. La resta pot
// ser qualsevol cosa, com la clau primària al final d'una entrada d'índex.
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
	return nil, src, fmt.Errorf("keyenc: Kind desconegut al camp %q", f.Name)
}

func wrap[T any](v T, rest []byte, err error) (any, []byte, error) {
	return v, rest, err
}

// Normalize converteix v al tipus canònic de k (int64, uint64, float64, string,
// []byte o bool). Retorna false si no és d'un tipus acceptat per Encode.
func (k Kind) Normalize(v any) (any, bool) {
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
	v, ok := f.Kind.Normalize(v)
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
