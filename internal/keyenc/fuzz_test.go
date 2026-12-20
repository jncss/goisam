package keyenc

import (
	"math"
	"reflect"
	"testing"
)

// FuzzSpecDecode decodes arbitrary keys of a composite key with every kind,
// ascending and descending: it must give an error and never panic, and what it
// decodes must be encoded and decoded again the same way.
//
//	go test ./internal/keyenc -run xxx -fuzz FuzzSpecDecode -fuzztime 1m
func FuzzSpecDecode(f *testing.F) {
	var spec Spec
	for i, k := range []Kind{Int64, Uint64, Float64, String, Bytes, Bool} {
		spec = append(spec, Field{Kind: k, Desc: i%2 == 1}, Field{Kind: k, Desc: i%2 == 0})
	}
	for _, vals := range [][]any{
		{int64(-1), int64(5), uint64(0), uint64(math.MaxUint64), 1.5, math.Inf(-1), "a\x00b", "", []byte{0, 0xff}, []byte{}, true, false},
		{int64(0)},
		{int64(math.MinInt64), int64(math.MaxInt64), uint64(7), uint64(8), -0.0, math.NaN(), "Àger", "zz"},
	} {
		key, err := spec.Encode(nil, vals...)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(key)
	}
	f.Fuzz(func(t *testing.T, key []byte) {
		_, _ = spec.PrefixLen(key)
		_, _ = spec[:3].PrefixLen(key)
		vals, err := spec.Decode(key)
		if err != nil {
			return
		}
		again, err := spec.Encode(nil, vals...)
		if err != nil {
			return // too large: a value can be decoded from a key that is too long
		}
		back, err := spec.Decode(again)
		if err != nil {
			t.Fatal(err)
		}
		if len(back) != len(vals) {
			t.Fatalf("%d values, and %d after encoding them again", len(vals), len(back))
		}
		for i := range vals {
			if x, ok := vals[i].(float64); ok && math.IsNaN(x) {
				continue
			}
			if !reflect.DeepEqual(back[i], vals[i]) {
				t.Fatalf("value %d: %#v, and after encoding it again %#v", i, vals[i], back[i])
			}
		}
	})
}
