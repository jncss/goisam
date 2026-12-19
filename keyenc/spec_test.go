package keyenc

import (
	"bytes"
	"cmp"
	"errors"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

type tuple struct {
	city    string
	age     int64
	balance float64
}

var specClients = Spec{
	{Name: "city", Kind: String},
	{Name: "age", Kind: Int64, Desc: true},
	{Name: "balance", Kind: Float64},
}

func cmpTuple(a, b tuple) int {
	if c := cmp.Compare(a.city, b.city); c != 0 {
		return c
	}
	if c := cmp.Compare(b.age, a.age); c != 0 { // descending
		return c
	}
	return cmpFloat(a.balance, b.balance)
}

func randTuple(rng *rand.Rand) tuple {
	cities := []string{"", "A", "Igualada", "Igualada\x00", "Igualadb", "Barcelona", "Zaragoza"}
	return tuple{
		city:    cities[rng.Intn(len(cities))],
		age:     int64(rng.Intn(5) - 2),
		balance: float64(rng.Intn(5)-2) / 2,
	}
}

func TestCompositeOrder(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for i := 0; i < 20000; i++ {
		a, b := randTuple(rng), randTuple(rng)
		ka, err := specClients.Encode(nil, a.city, a.age, a.balance)
		if err != nil {
			t.Fatal(err)
		}
		kb, _ := specClients.Encode(nil, b.city, b.age, b.balance)
		if got, want := sign(bytes.Compare(ka, kb)), sign(cmpTuple(a, b)); got != want {
			t.Fatalf("%+v vs %+v: got %d want %d", a, b, got, want)
		}
	}
}

func TestDecodeRoundTrip(t *testing.T) {
	key, err := specClients.Encode(nil, "Igualada", 42, 12.5)
	if err != nil {
		t.Fatal(err)
	}
	got, err := specClients.Decode(key)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{"Igualada", int64(42), 12.5}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
}

func TestAllKindsRoundTrip(t *testing.T) {
	s := Spec{
		{Name: "a", Kind: Int64}, {Name: "b", Kind: Uint64, Desc: true},
		{Name: "c", Kind: Float64, Desc: true}, {Name: "d", Kind: String},
		{Name: "e", Kind: Bytes, Desc: true}, {Name: "f", Kind: Bool},
	}
	vals := []any{int64(-5), uint64(7), -2.5, "hello", []byte{0, 1, 0}, true}
	key, err := s.Encode(nil, vals...)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Decode(key)
	if err != nil || !reflect.DeepEqual(got, vals) {
		t.Fatalf("got %#v err %v", got, err)
	}
}

func TestPartialKeyIsPrefix(t *testing.T) {
	full, _ := specClients.Encode(nil, "Igualada", 30, 1.0)
	part, err := specClients.Encode(nil, "Igualada")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(full, part) {
		t.Fatal("the partial key should be a prefix of the complete one")
	}
	// Another string that has "Igualada" as a prefix must NOT collide.
	other, _ := specClients.Encode(nil, "Igualadaa", 30, 1.0)
	if bytes.HasPrefix(other, part) {
		t.Fatal("\"Igualadaa\" should not have the prefix of \"Igualada\"")
	}
	dec, err := specClients.Decode(part)
	if err != nil || !reflect.DeepEqual(dec, []any{"Igualada"}) {
		t.Fatalf("partial decode: %#v %v", dec, err)
	}
}

func TestEncodeErrors(t *testing.T) {
	if _, err := specClients.Encode(nil, 5); !errors.Is(err, ErrType) {
		t.Fatalf("expected ErrType, got %v", err)
	}
	if _, err := specClients.Encode(nil, "x", 1, 1.0, "extra"); !errors.Is(err, ErrTooManyVals) {
		t.Fatalf("expected ErrTooManyVals, got %v", err)
	}
	if _, err := specClients.Encode(nil, strings.Repeat("x", MaxKeySize+1)); !errors.Is(err, ErrKeyTooLarge) {
		t.Fatalf("expected ErrKeyTooLarge, got %v", err)
	}
	// on error, dst must not be left with garbage appended
	base := []byte("pre")
	out, err := specClients.Encode(base, "ok", "malament")
	if err == nil || string(out) != "pre" {
		t.Fatalf("dst should be left intact: %q %v", out, err)
	}
}

func TestDecodeErrors(t *testing.T) {
	key, _ := specClients.Encode(nil, "x", 1, 1.0)
	if _, err := specClients.Decode(key[:len(key)-1]); err == nil {
		t.Fatal("expected an error with a truncated key")
	}
	if _, err := specClients.Decode(append(key, 0)); err == nil {
		t.Fatal("expected an error with extra bytes")
	}
}

func TestNullableOrderAndRoundTrip(t *testing.T) {
	ordered := []any{nil, int64(-5), int64(0), int64(7)}
	for _, desc := range []bool{false, true} {
		spec := Spec{{Name: "a", Kind: Int64, Nullable: true, Desc: desc}, {Name: "b", Kind: String, Nullable: true}}
		for i, x := range ordered {
			for j, y := range ordered {
				kx, err := spec.Encode(nil, x, "z")
				if err != nil {
					t.Fatal(err)
				}
				ky, _ := spec.Encode(nil, y, nil)
				want := cmp.Compare(i, j)
				if desc {
					want = -want
				}
				if want == 0 {
					want = 1 // "z" > NULL
				}
				if got := sign(bytes.Compare(kx, ky)); got != want {
					t.Fatalf("desc=%v %v vs %v: got %d want %d", desc, x, y, got, want)
				}
				if got, err := spec.Decode(ky); err != nil || !reflect.DeepEqual(got, []any{y, nil}) {
					t.Fatalf("%v, %v", got, err)
				}
			}
		}
	}
	if _, err := (Spec{{Name: "a", Kind: Int64}}).Encode(nil, nil); !errors.Is(err, ErrType) {
		t.Fatalf("NULL in a field that is not Nullable: %v", err)
	}
	bad := Spec{{Name: "a", Kind: Int64, Nullable: true}}
	if _, err := bad.Decode([]byte{9, 0, 0, 0, 0, 0, 0, 0, 0}); !errors.Is(err, ErrCorrupt) {
		t.Fatal(err)
	}
}

func TestPrefixLen(t *testing.T) {
	key, err := specClients.Encode(nil, "Igua\x00lada", 42, 12.5)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := specClients.PrefixLen(append(bytes.Clone(key), 1, 2, 3)); err != nil || n != len(key) {
		t.Fatal(n, err)
	}
	if _, err := specClients.PrefixLen(key[:len(key)-1]); !errors.Is(err, ErrShortKey) {
		t.Fatal(err)
	}
}

func TestEncodePrefix(t *testing.T) {
	words := []string{"", "a", "an", "an\x00", "an\x00b", "ana", "an\xff", "an\xff\xff", "b", "à", "An", "\xff"}
	for _, f := range []Field{{Kind: String}, {Kind: String, Desc: true}, {Kind: String, Nullable: true}, {Kind: String, Text: true, Desc: true, Nullable: true}} {
		s := Spec{{Name: "n", Kind: Int64}, f, {Name: "z", Kind: Bool}}
		fold := func(s string) string {
			if f.Text {
				return Fold(s)
			}
			return s
		}
		for _, p := range words {
			prefix, err := s.EncodePrefix([]byte("x"), 7, p)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range words {
				key, _ := s.Encode([]byte("x"), 7, w, true)
				if got, want := bytes.HasPrefix(key, prefix), strings.HasPrefix(fold(w), fold(p)); got != want {
					t.Errorf("%+v: %q starts with %q: %v", f, w, p, got)
				}
			}
			if key, err := s.Encode([]byte("x"), 7, nil, true); err == nil && bytes.HasPrefix(key, prefix) {
				t.Errorf("NULL does not start with %q", p)
			}
		}
		for _, vals := range [][]any{{}, {7}, {7, nil}, {7, 1}, {7, "a", true}} {
			if _, err := s.EncodePrefix(nil, vals...); !errors.Is(err, ErrType) {
				t.Errorf("%v: %v", vals, err)
			}
		}
		if _, err := s.EncodePrefix(nil, 7, "a", true, "x"); !errors.Is(err, ErrTooManyVals) {
			t.Error(err)
		}
	}
}
