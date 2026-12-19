package main

import (
	"errors"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jncss/goisam"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func dumpOf(t *testing.T, path string) string {
	t.Helper()
	code, out, errOut := exec("dump", path)
	if code != 0 {
		t.Fatal(errOut)
	}
	return out
}

func mustLoad(t *testing.T, in string, args ...string) string {
	t.Helper()
	code, out, errOut := execIn(in, append([]string{"load"}, args...)...)
	if code != 0 || errOut != "" {
		t.Fatalf("load: %d %s", code, errOut)
	}
	if code, _, errOut := exec("check", args[0]); code != 0 {
		t.Fatalf("check: %s", errOut)
	}
	return out
}

func noFile(t *testing.T, path string) {
	t.Helper()
	for _, p := range []string{path, path + ".tmp"} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: no hi ha de ser (%v)", p, err)
		}
	}
}

func randValue(rng *rand.Rand, f goisam.Field) any {
	if f.Nullable && rng.Intn(4) == 0 {
		return nil
	}
	b := make([]byte, rng.Intn(12))
	if rng.Intn(50) == 0 {
		b = make([]byte, 9000) // overflow
	}
	rng.Read(b)
	pick := rng.Intn(8)
	switch f.Kind {
	case goisam.Int64:
		return []int64{0, -1, math.MaxInt64, math.MinInt64, 1<<53 + 1, 7, 8, int64(rng.Uint64())}[pick]
	case goisam.Uint64:
		return []uint64{0, 1, math.MaxUint64, 1<<63 + 1, 5, 6, 7, rng.Uint64()}[pick]
	case goisam.Float64:
		return []float64{0, math.Copysign(0, -1), math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64, math.SmallestNonzeroFloat64, rng.NormFloat64()}[pick]
	case goisam.Bool:
		return pick < 4
	case goisam.Bytes:
		return b
	}
	return []string{"", "null", "NaN", "<a>\n\"\\\u2028\x00", "\ufffd", "çé🙂", `{"base64":"eA=="}`, string(b)}[pick]
}

// El que escriu dump, load ho ha de tornar a deixar exactament igual.
func TestDumpLoadRoundTrip(t *testing.T) {
	defer func(n int) { loadBatch = n }(loadBatch)
	for seed := range int64(20) {
		rng := rand.New(rand.NewSource(seed))
		loadBatch = []int{1, 3000, 16 << 20}[seed%3]
		src := filepath.Join(t.TempDir(), "a.db")
		db, err := goisam.Open(src, &goisam.Options{NoSync: true})
		must(t, err)
		names := []string{"taula", "definicio", "\"<ñ>\n", "camps"}
		for n, name := range names {
			d := goisam.Def{
				Name:   name,
				Fields: []goisam.Field{{Name: "id", Kind: goisam.Int64, Serial: true}},
				Key:    []goisam.KeyField{{Name: "id", Desc: rng.Intn(2) == 0}},
			}
			for i, k := range kinds {
				// Camps que es diuen com els de la capçalera.
				f := goisam.Field{Name: append(names[:3:3], "k3", "k4", "k5")[i], Kind: k, Nullable: rng.Intn(2) == 0}
				if rng.Intn(2) == 0 {
					f.Default = randValue(rng, f)
				}
				d.Fields = append(d.Fields, f)
			}
			d.Indexes = []goisam.Index{{Name: "i", Fields: []goisam.KeyField{{Name: "k5", Desc: true}, {Name: "taula"}}}}
			must(t, db.Update(func(tx *goisam.Tx) error {
				tb, err := tx.CreateTable(d)
				if err != nil {
					return err
				}
				for range 60 * n {
					row := []any{nil}
					for _, f := range d.Fields[1:] {
						row = append(row, randValue(rng, f))
					}
					if err := tb.Insert(row...); err != nil {
						return err
					}
				}
				if n > 1 { // el serial ha de recordar els esborrats
					return tb.Delete(int64(60 * n))
				}
				return nil
			}))
		}
		must(t, db.Close())

		want := dumpOf(t, src)
		file := filepath.Join(t.TempDir(), "d.json")
		must(t, os.WriteFile(file, []byte(want), 0o600))
		dst := filepath.Join(t.TempDir(), "b.db")
		if out := mustLoad(t, "", dst, file); out != "correcte: 4 taules, 358 registres\n" {
			t.Fatal(out)
		}
		if got := dumpOf(t, dst); got != want {
			t.Fatalf("llavor %d: no és igual\n%.2000s\n---\n%.2000s", seed, want, got)
		}
		if _, err := os.Stat(dst + ".tmp"); err == nil {
			t.Fatal("ha quedat el temporal")
		}
	}
}

const header = `{"taula":"t","definicio":{"camps":[{"nom":"id","tipus":"int64","serial":true},{"nom":"nom","tipus":"string"},{"nom":"edat","tipus":"uint64","nullable":true}],"clau":[{"camp":"id"}],"indexs":[{"nom":"n","camps":[{"camp":"nom"}],"unic":true}]}}`

// Entrada escrita a mà: ordre lliure, línies buides i camps que falten.
func TestLoadByHand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	mustLoad(t, header+"\r\n\n  {\"nom\": \"Anna\"}\n{\"edat\": 3, \"nom\": \"Biel\", \"id\": 10}\n{\"nom\":\"Carla\",\"edat\":null,\"id\":null}", path)
	want := `{"id":1,"nom":"Anna","edat":null}
{"id":10,"nom":"Biel","edat":3}
{"id":11,"nom":"Carla","edat":null}
`
	got := dumpOf(t, path)
	if _, rows, _ := strings.Cut(got, "\n"); rows != want {
		t.Fatal(got)
	}
	// S'afegeix a la taula que ja hi ha, i en crea una altra.
	out := mustLoad(t, header+"\n"+`{"nom":"David"}`+"\n"+strings.Replace(header, `"t"`, `"u"`, 1)+"\n"+`{"nom":"Anna"}`, path)
	if out != "correcte: 2 taules, 2 registres\n" {
		t.Fatal(out)
	}
	if got := dumpOf(t, path); !strings.Contains(got, want+`{"id":12,"nom":"David","edat":null}`) || !strings.Contains(got, `{"id":1,"nom":"Anna","edat":null}`) {
		t.Fatal(got)
	}
}

func TestLoadErrors(t *testing.T) {
	defer func(n int) { loadBatch = n }(loadBatch)
	loadBatch = 1 // un commit per línia: en un fitxer nou tampoc no n'ha de quedar res

	h := func(old, new string) string {
		s := strings.Replace(header, old, new, 1)
		if s == header {
			t.Fatalf("%q no hi és", old)
		}
		return s
	}
	ok := header + "\n" + `{"nom":"Zoe"}` + "\n"
	cases := []struct{ in, want string }{
		{"", "cap taula"},
		{"\n\n", "cap taula"},
		{`{"nom":"a"}`, "línia 1: abans del primer registre"},
		{ok + `{"nom":"Zoe"}`, "línia 3: table: valor duplicat"},
		{ok + `{"nom":"a","id":1}`, "línia 3: table: valor duplicat"},
		{ok + `{"edat":1}`, `falta el camp "nom"`},
		{ok + `{"nom":null}`, "línia 3"},
		{ok + `{"nom":"a","cognom":"b"}`, `cap camp "cognom"`},
		{ok + `{"nom":"a","Edat":1}`, `cap camp "Edat"`},
		{ok + `{"nom":"a","nom":"b"}`, `"nom" és repetit`},
		{ok + `{"nom":"a"`, "JSON incorrecte"},
		{ok + `{"nom":"a"} {"nom":"b"}`, "JSON incorrecte"},
		{ok + `["a"]`, "objecte JSON"},
		{ok + "{\"nom\":\"\xff\"}", "UTF-8"},
		{ok + `{"nom":1}`, "1 no és un valor string"},
		{ok + `{"nom":{"base64":"?"}}`, "base64 incorrecte"},
		{ok + `{"nom":{"base64":null}}`, "no és un valor string"},
		{ok + `{"nom":{"base64":"","x":1}}`, "no és un valor string"},
		{ok + `{"nom":"a","edat":-1}`, "no és un valor uint64"},
		{ok + `{"nom":"a","edat":1.5}`, "no és un valor uint64"},
		{ok + `{"nom":"a","id":9223372036854775808}`, "no és un valor int64"},
		{ok + `{"nom":"a","id":"7"}`, "no és un valor int64"},
		{ok + h(`"uint64"`, `"int32"`), "tipus desconegut"},
		{ok + h(`"unic":true`, `"unics":true`), "unics"},
		{ok + h(`"nullable":true`, `"nullable":false`), "una altra definició"},
		{ok + h(`,"unic":true`, ``), "una altra definició"},
		{ok + strings.Replace(h(`"t"`, `"u"`), `"camp":"id"`, `"camp":"no"`, 1), "definició incorrecta"},
		{ok + `{"taula":"u","definicio":{"camps":[{"nom":"a","tipus":"bool"}],"clau":[{"camp":"a"}]},"ultim_serial":3}`, "Serial"},
	}
	existing := filepath.Join(t.TempDir(), "e.db")
	mustLoad(t, header+"\n"+`{"nom":"Pau","id":1}`, existing)
	before := dumpOf(t, existing)
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "n.db")
		for _, p := range []string{path, existing} {
			code, out, errOut := execIn(c.in, "load", p)
			if code != 1 || out != "" || !strings.Contains(errOut, c.want) {
				t.Errorf("%.80q: %d %q %q, volia %q", c.in[max(0, len(c.in)-80):], code, out, errOut, c.want)
			}
		}
		noFile(t, path)
		if got := dumpOf(t, existing); got != before {
			t.Fatalf("%q ha canviat el fitxer:\n%s", c.in, got)
		}
	}
}

func TestLoadFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "n.db")
	if code, _, _ := exec("load", path, filepath.Join(dir, "no")); code != 1 {
		t.Fatal(code)
	}
	noFile(t, path)
	must(t, os.WriteFile(path+".tmp", []byte("meu"), 0o600))
	if code, _, errOut := execIn(header, "load", path); code != 1 || !strings.Contains(errOut, "ja existeix") {
		t.Fatal(code, errOut)
	}
	if b, _ := os.ReadFile(path + ".tmp"); string(b) != "meu" {
		t.Fatalf("%q", b)
	}
	must(t, os.Remove(path+".tmp"))
	must(t, os.WriteFile(path, []byte("no és goisam"), 0o600))
	if code, _, errOut := execIn(header, "load", path); code != 1 || !strings.Contains(errOut, "corrupte") {
		t.Fatal(code, errOut)
	}
	if b, _ := os.ReadFile(path); string(b) != "no és goisam" {
		t.Fatalf("%q", b)
	}
}

// Un registre que s'assembla a una capçalera no ho és.
func TestLoadRowThatLooksLikeAHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "n.db")
	in := `{"taula":"t","definicio":{"camps":[{"nom":"taula","tipus":"string"},{"nom":"definicio","tipus":"string"}],"clau":[{"camp":"taula"}]}}
{"taula":"t","definicio":{"base64":"/w=="}}
`
	mustLoad(t, in, path)
	if got := dumpOf(t, path); got != in {
		t.Fatal(got)
	}
}

func TestLoadRefs(t *testing.T) {
	type Node struct {
		ID   int64   `goisam:"id,key"`
		Pare *int64  `goisam:"pare,index,ref=nodes:cascade"`
		Z    string  `goisam:"z,index,ref=zones"` // va després per ordre alfabètic
		T    *string `goisam:"t,index:text"`
	}
	type Zona struct {
		ID string `goisam:"id,key"`
	}
	type arbre struct {
		goisam.Tables[arbre]
		Nodes *goisam.Store[Node] `goisam:"nodes"`
		Zones *goisam.Store[Zona] `goisam:"zones"`
	}
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "a.db"), filepath.Join(dir, "b.db")
	db, err := goisam.Open(src, nil)
	must(t, err)
	a, err := goisam.OpenAll[arbre](db)
	must(t, err)
	must(t, a.Zones.Insert(&Zona{"n"}))
	two := int64(2)
	must(t, a.Nodes.Insert(&Node{ID: 2, Z: "n"}))
	must(t, a.Nodes.Insert(&Node{ID: 1, Pare: &two, Z: "n"})) // el pare ve després
	must(t, db.Close())

	want := dumpOf(t, src)
	if !strings.Contains(want, `"ref":"zones"`) || !strings.Contains(want, `"ref":"nodes","cascade":true`) || !strings.Contains(want, `"text":true`) {
		t.Fatal(want)
	}
	defer func(n int) { loadBatch = n }(loadBatch)
	loadBatch = 1
	mustLoad(t, want, dst)
	if got := dumpOf(t, dst); got != want {
		t.Fatalf("%s\n%s", got, want)
	}
	// A un fitxer que ja té les taules, també si surten dos cops.
	header, _, _ := strings.Cut(want, "\n")
	more := header + "\n" + `{"id":8,"pare":9,"z":"s"}` + "\n" + header + "\n" + `{"id":9,"z":"s"}` + "\n"
	zones := want[strings.Index(want, `{"taula":"zones"`):]
	zones, _, _ = strings.Cut(zones, "\n")
	if code, _, errOut := execIn(more, "load", dst); code == 0 || !strings.Contains(errOut, "no existeix") {
		t.Fatal(errOut)
	}
	if got := dumpOf(t, dst); got != want {
		t.Fatal("ha quedat a mitges")
	}
	mustLoad(t, more+zones+"\n"+`{"id":"s"}`, dst)
	if got := dumpOf(t, dst); strings.Count(got, `"ref"`) != 2 || strings.Count(got, "\n") != 8 {
		t.Fatal(got)
	}
	// Una taula sola no es pot carregar sense l'altra.
	_, nodes, _ := exec("dump", src, "nodes")
	other := filepath.Join(dir, "c.db")
	if code, _, _ := execIn(nodes, "load", other); code == 0 {
		t.Fatal("falta la taula zones")
	}
	noFile(t, other)
}
