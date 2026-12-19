package main

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jncss/goisam"
	"github.com/jncss/goisam/btree"
	"github.com/jncss/goisam/pager"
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
			tb.Insert(int64(math.MaxInt64), "<é\"\n", 1.5, []byte{1, 2}),
			tb.Insert(1, "\xff", math.NaN(), []byte{}),
			tb.Insert(2, nil, math.Inf(-1), []byte{}),
		)
	})
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func exec(args ...string) (int, string, string) { return execIn("", args...) }

func execIn(in string, args ...string) (int, string, string) {
	var out, errOut strings.Builder
	code := run(args, strings.NewReader(in), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestDump(t *testing.T) {
	path := makeFile(t)
	tableT := `{"taula":"t","definicio":{"camps":[{"nom":"z","tipus":"int64","serial":true},{"nom":"a","tipus":"string","nullable":true},{"nom":"f","tipus":"float64"},{"nom":"b","tipus":"bytes"}],"clau":[{"camp":"z","desc":true}],"indexs":[{"nom":"i","camps":[{"camp":"a"}],"unic":true}]},"ultim_serial":9223372036854775807}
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

func TestCompact(t *testing.T) {
	path := makeFile(t)
	dst := filepath.Join(t.TempDir(), "nou.db")
	if code, out, errOut := exec("compact", path, dst); code != 0 || !strings.HasPrefix(out, "correcte: de ") || errOut != "" {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	_, a, _ := exec("dump", path)
	if code, b, _ := exec("dump", dst); code != 0 || a != b {
		t.Fatalf("%d\n%s\n%s", code, a, b)
	}
	if code, out, errOut := exec("compact", path, dst); code != 1 || out != "" || errOut == "" {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

// Un índex que no quadra es copia tal com és: ho ha de detectar la comprovació.
func TestCompactChecksTheCopy(t *testing.T) {
	path := makeFile(t)
	p, err := pager.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	w, err := p.BeginWrite()
	if err != nil {
		t.Fatal(err)
	}
	cat := btree.Edit(w, w.Root())
	def, _, err := cat.Get([]byte("t"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(def, &m); err != nil {
		t.Fatal(err)
	}
	m["Indexes"].([]any)[0].(map[string]any)["Root"] = 0 // índex buit
	m["Serial"] = json.Number("9223372036854775807")     // any el llegeix com a float64
	if def, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(cat.Put([]byte("t"), def), w.SetRoot(cat.Root()), w.Commit(), p.Close()); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := exec("compact", path, filepath.Join(t.TempDir(), "n")); code != 1 || out != "" || !strings.Contains(errOut, "no és correcta") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

// L'eina ha de poder obrir un fitxer que un programa té en mode compartit.
func TestToolOnSharedFile(t *testing.T) {
	path := makeFile(t)
	db, err := goisam.Open(path, &goisam.Options{Shared: true})
	if errors.Is(err, goisam.ErrNoShared) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, args := range [][]string{{"check", path}, {"dump", path}, {"compact", path, path + "2"}, {"backup", path, t.TempDir()}} {
		if code, _, errOut := exec(args...); code != 0 {
			t.Fatalf("%v: %s", args, errOut)
		}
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
	for _, args := range [][]string{{}, {"check"}, {"res", "x"}, {"check", "a", "b"}, {"dump", "a", "b", "c"}, {"compact", "a"}, {"load"}, {"load", "a", "b", "c"}, {"compact", "a", "b", "c"}} {
		if code, _, errOut := exec(args...); code != 2 || errOut != usage {
			t.Fatal(args, code)
		}
	}
}

func TestBackup(t *testing.T) {
	path, dir := makeFile(t), t.TempDir()
	for range 3 {
		code, out, errOut := exec("backup", path, dir, "2")
		name := strings.TrimSpace(strings.TrimPrefix(out, "correcte:"))
		if code != 0 || errOut != "" || filepath.Dir(name) != dir {
			t.Fatalf("%d\n%s\n%s", code, out, errOut)
		}
		_, a, _ := exec("dump", path)
		if _, b, _ := exec("dump", name); a != b {
			t.Fatalf("%s\n%s", a, b)
		}
	}
	if es, err := os.ReadDir(dir); err != nil || len(es) != 2 {
		t.Fatal(es, err)
	}
	if code, _, _ := exec("backup", path, dir); code != 0 { // sense n, no n'esborra cap
		t.Fatal(code)
	}
	if es, _ := os.ReadDir(dir); len(es) != 3 {
		t.Fatal(es)
	}
	for _, n := range []string{"0", "-1", "x"} {
		if code, _, _ := exec("backup", path, dir, n); code != 2 {
			t.Fatal(n, code)
		}
	}
	if code, out, errOut := exec("backup", path, filepath.Join(dir, "no")); code != 1 || out != "" || errOut == "" {
		t.Fatal(code, out, errOut)
	}

	db, err := goisam.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if again, err := goisam.Open(path, nil); err == nil {
		again.Close()
		t.Skip("aquest sistema no bloqueja els fitxers")
	}
	for _, args := range [][]string{{"backup", path, dir}, {"show", path}, {"check", path}, {"dump", path}, {"load", path}} {
		if code, _, errOut := exec(args...); code != 1 || !strings.Contains(errOut, "Options.Shared") {
			t.Fatal(args, code, errOut)
		}
	}
}
