package record

import (
	"math"
	"math/rand"
	"reflect"
	"testing"
)

// FuzzDecode decodes arbitrary bytes: it must give an error and never panic,
// and what it decodes must be encoded and decoded again the same way.
//
//	go test ./internal/record -run xxx -fuzz FuzzDecode -fuzztime 1m
func FuzzDecode(f *testing.F) {
	var types []Type
	for _, k := range allKinds {
		types = append(types, Type{Kind: k}, Type{Kind: k, Nullable: true})
	}
	l := NewLayout(3, types)
	rng := rand.New(rand.NewSource(1))
	for range 20 {
		vals := make([]any, len(types))
		for i, t := range types {
			vals[i] = randValue(rng, t)
		}
		rec, err := l.Append(nil, vals)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(rec)
	}
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, rec []byte) {
		_, _ = Version(rec)
		vals, err := l.Decode(rec)
		for i := range types {
			v, errGet := l.Get(rec, i)
			if err == nil && (errGet != nil || !same(v, vals[i])) {
				t.Fatalf("field %d: Get gives %v, %v and Decode %v", i, v, errGet, vals[i])
			}
		}
		if err != nil {
			return
		}
		again, err := l.Append(nil, vals)
		if err != nil {
			t.Fatalf("what Decode gives cannot be encoded: %v", err)
		}
		back, err := l.Decode(again)
		if err != nil {
			t.Fatal(err)
		}
		for i := range vals {
			if !same(back[i], vals[i]) {
				t.Fatalf("field %d: %v, and after encoding it again %v", i, vals[i], back[i])
			}
		}
	})
}

// same is reflect.DeepEqual, but with NaN equal to itself.
func same(a, b any) bool {
	if x, ok := a.(float64); ok && math.IsNaN(x) {
		y, ok := b.(float64)
		return ok && math.IsNaN(y)
	}
	return reflect.DeepEqual(a, b)
}
