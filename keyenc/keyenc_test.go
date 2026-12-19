package keyenc

import (
	"bytes"
	"cmp"
	"math"
	"math/rand"
	"testing"
)

func sign(n int) int { return cmp.Compare(n, 0) }

// cmpFloat defineix l'ordre esperat: -Inf < ... < -0 == +0 < ... < +Inf < NaN.
func cmpFloat(a, b float64) int {
	an, bn := a != a, b != b
	switch {
	case an && bn:
		return 0
	case an:
		return 1
	case bn:
		return -1
	}
	return cmp.Compare(a, b)
}

func withDesc(c int, desc bool) int {
	if desc {
		return -c
	}
	return c
}

func TestInt64Order(t *testing.T) {
	vals := []int64{math.MinInt64, math.MinInt64 + 1, -1 << 32, -256, -1, 0, 1, 255, 256, 1 << 32, math.MaxInt64 - 1, math.MaxInt64}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 500; i++ {
		vals = append(vals, int64(rng.Uint64()))
	}
	for _, desc := range []bool{false, true} {
		for _, a := range vals {
			ka := AppendInt64(nil, a, desc)
			got, rest, err := ConsumeInt64(ka, desc)
			if err != nil || got != a || len(rest) != 0 {
				t.Fatalf("roundtrip %d desc=%v: %d %v", a, desc, got, err)
			}
			for _, b := range vals[:40] {
				kb := AppendInt64(nil, b, desc)
				want := withDesc(cmp.Compare(a, b), desc)
				if got := sign(bytes.Compare(ka, kb)); got != want {
					t.Fatalf("int64 %d vs %d desc=%v: got %d want %d", a, b, desc, got, want)
				}
			}
		}
	}
}

func TestUint64Order(t *testing.T) {
	vals := []uint64{0, 1, 255, 256, 1 << 63, math.MaxUint64 - 1, math.MaxUint64}
	for _, desc := range []bool{false, true} {
		for _, a := range vals {
			for _, b := range vals {
				ka, kb := AppendUint64(nil, a, desc), AppendUint64(nil, b, desc)
				if got, want := sign(bytes.Compare(ka, kb)), withDesc(cmp.Compare(a, b), desc); got != want {
					t.Fatalf("uint64 %d vs %d desc=%v", a, b, desc)
				}
			}
		}
	}
}

func TestFloat64Order(t *testing.T) {
	vals := []float64{
		math.Inf(-1), -math.MaxFloat64, -1e10, -1, -math.SmallestNonzeroFloat64,
		math.Copysign(0, -1), 0, math.SmallestNonzeroFloat64, 1e-300, 1, 1e10,
		math.MaxFloat64, math.Inf(1), math.NaN(),
	}
	for _, desc := range []bool{false, true} {
		for _, a := range vals {
			ka := AppendFloat64(nil, a, desc)
			got, _, err := ConsumeFloat64(ka, desc)
			if err != nil || cmpFloat(got, a) != 0 {
				t.Fatalf("roundtrip %v: %v %v", a, got, err)
			}
			for _, b := range vals {
				kb := AppendFloat64(nil, b, desc)
				if g, w := sign(bytes.Compare(ka, kb)), withDesc(cmpFloat(a, b), desc); g != w {
					t.Fatalf("float %v vs %v desc=%v: got %d want %d", a, b, desc, g, w)
				}
			}
		}
	}
	if !bytes.Equal(AppendFloat64(nil, math.Copysign(0, -1), false), AppendFloat64(nil, 0, false)) {
		t.Fatal("-0 i +0 haurien de codificar igual")
	}
}

func TestBoolOrder(t *testing.T) {
	for _, desc := range []bool{false, true} {
		kf, kt := AppendBool(nil, false, desc), AppendBool(nil, true, desc)
		if got, want := sign(bytes.Compare(kf, kt)), withDesc(-1, desc); got != want {
			t.Fatalf("bool desc=%v", desc)
		}
		for _, v := range []bool{false, true} {
			got, _, err := ConsumeBool(AppendBool(nil, v, desc), desc)
			if err != nil || got != v {
				t.Fatalf("bool roundtrip")
			}
		}
	}
}

func randBytes(rng *rand.Rand) []byte {
	n := rng.Intn(6)
	b := make([]byte, n)
	for i := range b {
		// molts zeros i 0xFF per estressar l'escapament
		switch rng.Intn(4) {
		case 0:
			b[i] = 0x00
		case 1:
			b[i] = 0xFF
		case 2:
			b[i] = 0x01
		default:
			b[i] = byte(rng.Intn(256))
		}
	}
	return b
}

func TestBytesOrderAndRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for _, desc := range []bool{false, true} {
		for i := 0; i < 20000; i++ {
			a, b := randBytes(rng), randBytes(rng)
			ka, kb := AppendBytes(nil, a, desc), AppendBytes(nil, b, desc)
			if got, want := sign(bytes.Compare(ka, kb)), withDesc(sign(bytes.Compare(a, b)), desc); got != want {
				t.Fatalf("bytes %x vs %x desc=%v: got %d want %d", a, b, desc, got, want)
			}
			back, rest, err := ConsumeBytes(ka, desc)
			if err != nil || !bytes.Equal(back, a) || len(rest) != 0 {
				t.Fatalf("roundtrip %x desc=%v: %x %v", a, desc, back, err)
			}
		}
	}
}

func TestStringEqualsBytes(t *testing.T) {
	s := "Igualada\x00cap"
	if !bytes.Equal(AppendString(nil, s, false), AppendBytes(nil, []byte(s), false)) {
		t.Fatal("string i bytes haurien de codificar igual")
	}
	if !bytes.Equal(AppendString(nil, s, true), AppendBytes(nil, []byte(s), true)) {
		t.Fatal("string i bytes (desc) haurien de codificar igual")
	}
}

func TestConsumeErrors(t *testing.T) {
	if _, _, err := ConsumeInt64([]byte{1, 2, 3}, false); err != ErrShortKey {
		t.Fatalf("esperava ErrShortKey, rebut %v", err)
	}
	if _, _, err := ConsumeBytes([]byte("abc"), false); err != ErrShortKey {
		t.Fatalf("esperava ErrShortKey, rebut %v", err)
	}
	if _, _, err := ConsumeBytes([]byte{'a', 0x00}, false); err != ErrShortKey {
		t.Fatalf("esperava ErrShortKey, rebut %v", err)
	}
	if _, _, err := ConsumeBytes([]byte{'a', 0x00, 0x07}, false); err != ErrCorrupt {
		t.Fatalf("esperava ErrCorrupt, rebut %v", err)
	}
	if _, _, err := ConsumeBool([]byte{7}, false); err != ErrCorrupt {
		t.Fatalf("esperava ErrCorrupt, rebut %v", err)
	}
}

func TestPrefixEnd(t *testing.T) {
	cases := []struct{ in, want []byte }{
		{[]byte("abc"), []byte("abd")},
		{[]byte{0x01, 0xFF}, []byte{0x02}},
		{[]byte{0xFF, 0xFF}, nil},
		{nil, nil},
	}
	for _, c := range cases {
		if got := PrefixEnd(c.in); !bytes.Equal(got, c.want) || (got == nil) != (c.want == nil) {
			t.Fatalf("PrefixEnd(%x) = %x, esperat %x", c.in, got, c.want)
		}
	}
	// totes les claus amb prefix p són < PrefixEnd(p)
	p := AppendString(nil, "Igualada", false)
	end := PrefixEnd(p)
	k := AppendInt64(append([]byte(nil), p...), math.MaxInt64, false)
	if bytes.Compare(k, end) >= 0 {
		t.Fatal("la clau amb prefix hauria de ser < PrefixEnd")
	}
}

func FuzzBytes(f *testing.F) {
	f.Add([]byte("a"), []byte("a\x00"))
	f.Add([]byte{}, []byte{0})
	f.Add([]byte{0, 0xFF}, []byte{0, 0xFF, 0})
	f.Fuzz(func(t *testing.T, a, b []byte) {
		for _, desc := range []bool{false, true} {
			ka, kb := AppendBytes(nil, a, desc), AppendBytes(nil, b, desc)
			if got, want := sign(bytes.Compare(ka, kb)), withDesc(sign(bytes.Compare(a, b)), desc); got != want {
				t.Fatalf("ordre: %x vs %x desc=%v", a, b, desc)
			}
			back, rest, err := ConsumeBytes(ka, desc)
			if err != nil || !bytes.Equal(back, a) || len(rest) != 0 {
				t.Fatalf("roundtrip: %x", a)
			}
		}
	})
}

func FuzzConsumeBytes(f *testing.F) {
	f.Add([]byte{'a', 0, 1})
	f.Fuzz(func(t *testing.T, src []byte) {
		// no ha de fer panic amb entrada arbitrària
		ConsumeBytes(src, false)
		ConsumeBytes(src, true)
		ConsumeFloat64(src, false)
		ConsumeInt64(src, true)
	})
}
