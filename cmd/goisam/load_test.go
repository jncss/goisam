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
			t.Fatalf("%s: it must not be there (%v)", p, err)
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

// What dump writes, load must leave exactly the same again.
func TestDumpLoadRoundTrip(t *testing.T) {
	defer func(n int) { loadBatch = n }(loadBatch)
	for seed := range int64(20) {
		rng := rand.New(rand.NewSource(seed))
		loadBatch = []int{1, 3000, 16 << 20}[seed%3]
		src := filepath.Join(t.TempDir(), "a.db")
		db, err := goisam.Open(src, &goisam.Options{NoSync: true})
		must(t, err)
		names := []string{"table", "definition", "\"<ñ>\n", "fields"}
		for n, name := range names {
			d := goisam.Def{
				Name:   name,
				Fields: []goisam.Field{{Name: "id", Kind: goisam.Int64, Serial: true}},
				Key:    []goisam.KeyField{{Name: "id", Desc: rng.Intn(2) == 0}},
			}
			for i, k := range kinds {
				// Fields with the same names as those of the header.
				f := goisam.Field{Name: append(names[:3:3], "k3", "k4", "k5")[i], Kind: k, Nullable: rng.Intn(2) == 0}
				if rng.Intn(2) == 0 {
					f.Default = randValue(rng, f)
				}
				d.Fields = append(d.Fields, f)
			}
			d.Indexes = []goisam.Index{{Name: "i", Fields: []goisam.KeyField{{Name: "k5", Desc: true}, {Name: "table"}}}}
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
				if n > 1 { // the serial must remember the deleted ones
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
		if out := mustLoad(t, "", dst, file); out != "ok: 4 tables, 358 records\n" {
			t.Fatal(out)
		}
		if got := dumpOf(t, dst); got != want {
			t.Fatalf("seed %d: it is not the same\n%.2000s\n---\n%.2000s", seed, want, got)
		}
		if _, err := os.Stat(dst + ".tmp"); err == nil {
			t.Fatal("the temporary file was left behind")
		}
	}
}

const header = `{"table":"t","definition":{"fields":[{"name":"id","type":"int64","serial":true},{"name":"name","type":"string"},{"name":"age","type":"uint64","nullable":true}],"key":[{"field":"id"}],"indexes":[{"name":"n","fields":[{"field":"name"}],"unique":true}]}}`

// Hand-written input: free order, empty lines and missing fields.
func TestLoadByHand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	mustLoad(t, header+"\r\n\n  {\"name\": \"Anna\"}\n{\"age\": 3, \"name\": \"Biel\", \"id\": 10}\n{\"name\":\"Carla\",\"age\":null,\"id\":null}", path)
	want := `{"id":1,"name":"Anna","age":null}
{"id":10,"name":"Biel","age":3}
{"id":11,"name":"Carla","age":null}
`
	got := dumpOf(t, path)
	if _, rows, _ := strings.Cut(got, "\n"); rows != want {
		t.Fatal(got)
	}
	// It is added to the table that is already there, and another one is created.
	out := mustLoad(t, header+"\n"+`{"name":"David"}`+"\n"+strings.Replace(header, `"t"`, `"u"`, 1)+"\n"+`{"name":"Anna"}`, path)
	if out != "ok: 2 tables, 2 records\n" {
		t.Fatal(out)
	}
	if got := dumpOf(t, path); !strings.Contains(got, want+`{"id":12,"name":"David","age":null}`) || !strings.Contains(got, `{"id":1,"name":"Anna","age":null}`) {
		t.Fatal(got)
	}
}

func TestLoadErrors(t *testing.T) {
	defer func(n int) { loadBatch = n }(loadBatch)
	loadBatch = 1 // one commit per line: in a new file nothing must be left either

	h := func(old, new string) string {
		s := strings.Replace(header, old, new, 1)
		if s == header {
			t.Fatalf("%q not there", old)
		}
		return s
	}
	ok := header + "\n" + `{"name":"Zoe"}` + "\n"
	cases := []struct{ in, want string }{
		{"", "no tables"},
		{"\n\n", "no tables"},
		{`{"name":"a"}`, "line 1: the line {"},
		{ok + `{"name":"Zoe"}`, "line 3: goisam: duplicate value"},
		{ok + `{"name":"a","id":1}`, "line 3: goisam: duplicate value"},
		{ok + `{"age":1}`, `field "name" is missing`},
		{ok + `{"name":null}`, "line 3"},
		{ok + `{"name":"a","surname":"b"}`, `no field "surname"`},
		{ok + `{"name":"a","Age":1}`, `no field "Age"`},
		{ok + `{"name":"a","name":"b"}`, `"name" is repeated`},
		{ok + `{"name":"a"`, "invalid JSON"},
		{ok + `{"name":"a"} {"name":"b"}`, "invalid JSON"},
		{ok + `["a"]`, "JSON object"},
		{ok + "{\"name\":\"\xff\"}", "UTF-8"},
		{ok + `{"name":1}`, "1 is not a valid string"},
		{ok + `{"name":{"base64":"?"}}`, "invalid base64"},
		{ok + `{"name":{"base64":null}}`, "is not a valid string"},
		{ok + `{"name":{"base64":"","x":1}}`, "is not a valid string"},
		{ok + `{"name":"a","age":-1}`, "is not a valid uint64"},
		{ok + `{"name":"a","age":1.5}`, "is not a valid uint64"},
		{ok + `{"name":"a","id":9223372036854775808}`, "is not a valid int64"},
		{ok + `{"name":"a","id":"7"}`, "is not a valid int64"},
		{ok + h(`"uint64"`, `"int32"`), "unknown type"},
		{ok + h(`"unique":true`, `"uniques":true`), "uniques"},
		{ok + h(`"nullable":true`, `"nullable":false`), "different definition"},
		{ok + h(`,"unique":true`, ``), "different definition"},
		{ok + strings.Replace(h(`"t"`, `"u"`), `"field":"id"`, `"field":"no"`, 1), "invalid definition"},
		{ok + `{"table":"u","definition":{"fields":[{"name":"a","type":"bool"}],"key":[{"field":"a"}]},"last_serial":3}`, "Serial"},
	}
	existing := filepath.Join(t.TempDir(), "e.db")
	mustLoad(t, header+"\n"+`{"name":"Pau","id":1}`, existing)
	before := dumpOf(t, existing)
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "n.db")
		for _, p := range []string{path, existing} {
			code, out, errOut := execIn(c.in, "load", p)
			if code != 1 || out != "" || !strings.Contains(errOut, c.want) {
				t.Errorf("%.80q: %d %q %q, want %q", c.in[max(0, len(c.in)-80):], code, out, errOut, c.want)
			}
		}
		noFile(t, path)
		if got := dumpOf(t, existing); got != before {
			t.Fatalf("%q changed the file:\n%s", c.in, got)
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
	must(t, os.WriteFile(path+".tmp", []byte("mine"), 0o600))
	if code, _, errOut := execIn(header, "load", path); code != 1 || !strings.Contains(errOut, "already exists") {
		t.Fatal(code, errOut)
	}
	if b, _ := os.ReadFile(path + ".tmp"); string(b) != "mine" {
		t.Fatalf("%q", b)
	}
	must(t, os.Remove(path+".tmp"))
	must(t, os.WriteFile(path, []byte("not goisam"), 0o600))
	if code, _, errOut := execIn(header, "load", path); code != 1 || !strings.Contains(errOut, "corrupt") {
		t.Fatal(code, errOut)
	}
	if b, _ := os.ReadFile(path); string(b) != "not goisam" {
		t.Fatalf("%q", b)
	}
}

// A record that looks like a header is not one.
func TestLoadRowThatLooksLikeAHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "n.db")
	in := `{"table":"t","definition":{"fields":[{"name":"table","type":"string"},{"name":"definition","type":"string"}],"key":[{"field":"table"}]}}
{"table":"t","definition":{"base64":"/w=="}}
`
	mustLoad(t, in, path)
	if got := dumpOf(t, path); got != in {
		t.Fatal(got)
	}
}

func TestLoadRefs(t *testing.T) {
	type Node struct {
		ID     int64   `goisam:"id,key"`
		Parent *int64  `goisam:"parent,index,ref=nodes:cascade"`
		Z      string  `goisam:"z,index,ref=zones"` // it goes later in alphabetical order
		T      *string `goisam:"t,index:text"`
	}
	type Zone struct {
		ID string `goisam:"id,key"`
	}
	type tree struct {
		goisam.Tables[tree]
		Nodes *goisam.Store[Node] `goisam:"nodes"`
		Zones *goisam.Store[Zone] `goisam:"zones"`
	}
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "a.db"), filepath.Join(dir, "b.db")
	db, err := goisam.Open(src, nil)
	must(t, err)
	a, err := goisam.OpenAll[tree](db)
	must(t, err)
	must(t, a.Zones.Insert(&Zone{"n"}))
	two := int64(2)
	must(t, a.Nodes.Insert(&Node{ID: 2, Z: "n"}))
	must(t, a.Nodes.Insert(&Node{ID: 1, Parent: &two, Z: "n"})) // the parent comes later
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
	// To a file that already has the tables, also if they come up twice.
	header, _, _ := strings.Cut(want, "\n")
	more := header + "\n" + `{"id":8,"parent":9,"z":"s"}` + "\n" + header + "\n" + `{"id":9,"z":"s"}` + "\n"
	zones := want[strings.Index(want, `{"table":"zones"`):]
	zones, _, _ = strings.Cut(zones, "\n")
	if code, _, errOut := execIn(more, "load", dst); code == 0 || !strings.Contains(errOut, "does not exist") {
		t.Fatal(errOut)
	}
	if got := dumpOf(t, dst); got != want {
		t.Fatal("it was left half done")
	}
	mustLoad(t, more+zones+"\n"+`{"id":"s"}`, dst)
	if got := dumpOf(t, dst); strings.Count(got, `"ref"`) != 2 || strings.Count(got, "\n") != 8 {
		t.Fatal(got)
	}
	// A single table cannot be loaded without the other one.
	_, nodes, _ := exec("dump", src, "nodes")
	other := filepath.Join(dir, "c.db")
	if code, _, _ := execIn(nodes, "load", other); code == 0 {
		t.Fatal("table zones is missing")
	}
	noFile(t, other)
}
