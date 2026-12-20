package record

import (
	"errors"
	"math"
	"math/rand"
	"reflect"
	"testing"

	"github.com/jncss/goisam/internal/keyenc"
)

var allKinds = []keyenc.Kind{keyenc.Int64, keyenc.Uint64, keyenc.Float64, keyenc.String, keyenc.Bytes, keyenc.Bool}

func randValue(rng *rand.Rand, t Type) any {
	if t.Nullable && rng.Intn(3) == 0 {
		return nil
	}
	b := make([]byte, rng.Intn(20))
	rng.Read(b)
	switch t.Kind {
	case keyenc.Int64:
		return int64(rng.Uint64())
	case keyenc.Uint64:
		return rng.Uint64()
	case keyenc.Float64:
		return rng.NormFloat64()
	case keyenc.String:
		return string(b)
	case keyenc.Bytes:
		return b
	}
	return rng.Intn(2) == 0
}

func randLayout(rng *rand.Rand) (*Layout, []any) {
	types := make([]Type, rng.Intn(20))
	vals := make([]any, len(types))
	for i := range types {
		types[i] = Type{Name: "c", Kind: allKinds[rng.Intn(len(allKinds))], Nullable: rng.Intn(2) == 0}
		vals[i] = randValue(rng, types[i])
	}
	return NewLayout(uint16(rng.Intn(1<<16)), types), vals
}

func TestRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for range 5000 {
		l, vals := randLayout(rng)
		buf, err := l.Append([]byte("prefix"), vals)
		if err != nil {
			t.Fatal(err)
		}
		rec := buf[len("prefix"):]
		if v, err := Version(rec); err != nil || v != l.version {
			t.Fatal(v, err)
		}
		got, err := l.Decode(rec)
		if err != nil || !reflect.DeepEqual(got, vals) {
			t.Fatalf("%v\n%v\n%v", got, vals, err)
		}
		clear(buf) // the values must not share memory with the record
		if !reflect.DeepEqual(got, vals) {
			t.Fatal("the values are aliases of the record")
		}
	}
}

func TestSpecialFloats(t *testing.T) {
	l := NewLayout(1, []Type{{Kind: keyenc.Float64}})
	for _, f := range []float64{math.Copysign(0, -1), math.Inf(-1), math.NaN()} {
		rec, _ := l.Append(nil, []any{f})
		v, err := l.Get(rec, 0)
		if err != nil || math.Float64bits(v.(float64)) != math.Float64bits(f) {
			t.Fatal(f, v, err)
		}
	}
}

func TestAppendErrors(t *testing.T) {
	l := NewLayout(1, []Type{{Name: "a", Kind: keyenc.Int64}, {Name: "b", Kind: keyenc.String, Nullable: true}})
	for _, vals := range [][]any{{1}, {1, "x", 2}, {nil, "x"}, {"1", "x"}, {1, 2}} {
		if got, err := l.Append([]byte("p"), vals); !errors.Is(err, ErrType) || string(got) != "p" {
			t.Errorf("%v: %q, %v", vals, got, err)
		}
	}
}

func TestCorruptNeverPanics(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for range 20000 {
		l, vals := randLayout(rng)
		rec, _ := l.Append(nil, vals)
		if rng.Intn(2) == 0 {
			rec = rec[:rng.Intn(len(rec)+1)]
		}
		for range rng.Intn(4) {
			if len(rec) > 2 {
				rec[2+rng.Intn(len(rec)-2)] = byte(rng.Intn(256))
			}
		}
		if _, err := l.Decode(rec); err != nil && !errors.Is(err, ErrCorrupt) {
			t.Fatal(err)
		}
	}
	l := NewLayout(1, []Type{{Kind: keyenc.String}, {Kind: keyenc.Int64}})
	rec, _ := l.Append(nil, []any{"hello", 1})
	if _, err := NewLayout(2, l.types).Decode(rec); !errors.Is(err, ErrCorrupt) {
		t.Fatal(err)
	}
	if _, err := l.Decode(rec[:len(rec)-1]); !errors.Is(err, ErrCorrupt) {
		t.Fatal(err)
	}
	rec[versionSize] = 1 // NULL in a field that does not accept it
	if _, err := l.Decode(rec); !errors.Is(err, ErrCorrupt) {
		t.Fatal(err)
	}
}
