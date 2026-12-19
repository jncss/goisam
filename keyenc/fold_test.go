package keyenc

import (
	"bytes"
	"hash/crc32"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestFold(t *testing.T) {
	for in, want := range map[string]string{
		"":                           "",
		"ja simple 123!":             "ja simple 123!",
		"Àngels":                     "angels",
		"ANGELS":                     "angels",
		"A\u0300ngels":               "angels", // l'accent a part, com a macOS
		"Col·legi":                   "collegi",
		"COL\u013fEGI":               "collegi", // Ŀ en un sol caràcter
		"L’Hospitalet":               "l'hospitalet",
		"Conca de Barberà, Çilla":    "conca de barbera, cilla",
		"Pingüí":                     "pingui",
		"Núñez":                      "nunez",
		"STRAẞE Straße":              "strasse strasse",
		"Æsir Œuvre Øre Łódź İzmir":  "aesir oeuvre ore lodz izmir",
		"Ἀθῆναι ΣΟΦΌΣ σοφός":         "αθηναι σοφοσ σοφοσ",
		"Йод Ёлка":                   "иод елка",
		"日本 🙂":                       "日本 🙂",
		"a\xffÀ\xc3":                 "a\xffa\xc3", // UTF-8 incorrecte
		"\ufffdX":                    "\ufffdx",
		"sense canvis fins al final": "sense canvis fins al final",
		"0123456789 fins al finaL":   "0123456789 fins al final",
	} {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, volia %q", in, got, want)
		}
	}
}

// TestFoldIsStable falla si Fold canvia per a algun caràcter. Si passa, no s'ha
// de tocar el número sinó Fold: els índexs que ja hi ha desats quedarien malmesos.
func TestFoldIsStable(t *testing.T) {
	h := crc32.NewIEEE()
	for r := range rune(unicode.MaxRune + 1) {
		if !utf8.ValidRune(r) {
			continue
		}
		f := Fold(string(r))
		if Fold(f) != f {
			t.Errorf("Fold(%q) = %q, que encara es pot simplificar", r, f)
		}
		h.Write([]byte(f))
		h.Write([]byte{0})
	}
	if got := h.Sum32(); got != 0x5ee74b2e {
		t.Errorf("Fold ha canviat: %#x", got)
	}
}

func TestTextField(t *testing.T) {
	for _, desc := range []bool{false, true} {
		s := Spec{{Name: "nom", Kind: String, Desc: desc, Nullable: true, Text: true}, {Name: "n", Kind: Int64}}
		a, err := s.Encode(nil, "Àngels", 1)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := s.Encode(nil, "ANGELS")
		if !bytes.HasPrefix(a, b) {
			t.Error("haurien de coincidir")
		}
		if v, err := s.Decode(a); err != nil || v[0] != "angels" || v[1] != int64(1) {
			t.Error(v, err)
		}
		z, _ := s.Encode(nil, "Zoe")
		if (bytes.Compare(a, z) < 0) == desc {
			t.Error("ordre incorrecte")
		}
		if _, err := s.Encode(nil, nil, 1); err != nil {
			t.Error(err)
		}
	}
}

func BenchmarkFold(b *testing.B) {
	for _, s := range []string{"nom sense res", "Nom Corrent", "Àngels Núñez"} {
		b.Run(s, func(b *testing.B) {
			for range b.N {
				Fold(s)
			}
		})
	}
}
