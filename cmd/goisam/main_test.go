package main

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jncss/goisam"
)

func makeFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := goisam.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.Update(func(tx *goisam.Tx) error {
		if _, err := tx.CreateTable(goisam.Def{
			Name:   "buida",
			Fields: []goisam.Field{{Name: "k", Kind: goisam.Bool}},
			Key:    []goisam.KeyField{{Name: "k"}},
		}); err != nil {
			return err
		}
		tb, err := tx.CreateTable(goisam.Def{
			Name: "t",
			Fields: []goisam.Field{
				{Name: "z", Kind: goisam.Int64, Serial: true}, {Name: "a", Kind: goisam.String, Nullable: true},
				{Name: "f", Kind: goisam.Float64}, {Name: "b", Kind: goisam.Bytes},
			},
			Key:     []goisam.KeyField{{Name: "z", Desc: true}},
			Indexes: []goisam.Index{{Name: "i", Fields: []goisam.KeyField{{Name: "a"}}, Unique: true}},
		})
		if err != nil {
			return err
		}
		return errors.Join(
			tb.Insert(math.MaxInt64, "<é\"\n", 1.5, []byte{1, 2}),
			tb.Insert(1, "\xff", math.NaN(), []byte{}),
			tb.Insert(2, nil, math.Inf(-1), []byte{}),
		)
	})
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func exec(args ...string) (int, string, string) {
	var out, errOut strings.Builder
	code := run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestDump(t *testing.T) {
	path := makeFile(t)
	tableT := `{"taula":"t","definicio":{"camps":[{"nom":"z","tipus":"int64","serial":true},{"nom":"a","tipus":"string","nullable":true},{"nom":"f","tipus":"float64"},{"nom":"b","tipus":"bytes"}],"clau":[{"camp":"z","desc":true}],"indexs":[{"nom":"i","camps":[{"camp":"a"}],"unic":true}]}}
{"z":9223372036854775807,"a":"\u003cé\"\n","f":1.5,"b":"AQI="}
{"z":2,"a":null,"f":"-Inf","b":""}
{"z":1,"a":{"base64":"/w=="},"f":"NaN","b":""}
`
	empty := `{"taula":"buida","definicio":{"camps":[{"nom":"k","tipus":"bool"}],"clau":[{"camp":"k"}]}}` + "\n"
	if code, out, errOut := exec("dump", path); code != 0 || out != empty+tableT || errOut != "" {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	if code, out, _ := exec("dump", path, "t"); code != 0 || out != tableT {
		t.Fatalf("%d\n%s", code, out)
	}
	if code, out, errOut := exec("dump", path, "res"); code != 1 || out != "" || !strings.Contains(errOut, "no existeix") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

func TestCheck(t *testing.T) {
	path := makeFile(t)
	if code, out, errOut := exec("check", path); code != 0 || !strings.HasPrefix(out, "correcte: 2 taules") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 2 * 4096; i < len(b); i += 4096 {
		b[i+100] ^= 1
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := exec("check", path); code != 1 || out != "" || !strings.Contains(errOut, "corrupte") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

func TestUsage(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no")
	if code, _, _ := exec("check", missing); code != 1 {
		t.Fatal(code)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("no s'ha de crear el fitxer")
	}
	for _, args := range [][]string{{}, {"check"}, {"res", "x"}, {"check", "a", "b"}, {"dump", "a", "b", "c"}} {
		if code, _, errOut := exec(args...); code != 2 || errOut != usage {
			t.Fatal(args, code)
		}
	}
}
