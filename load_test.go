package goisam

import (
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dumpOf(t *testing.T, path string, tables ...string) string {
	t.Helper()
	db, err := Open(path, &Options{MustExist: true, ReadOnly: true})
	must(t, err)
	defer db.Close()
	var b strings.Builder
	must(t, db.Dump(&b, tables...))
	return b.String()
}

// loadErr loads in into path, and tells what the error says.
func loadErr(in, path string) string {
	if _, err := Load(path, strings.NewReader(in)); err != nil {
		return err.Error()
	}
	return ""
}

// mustLoad loads in, or the file of args[1], into args[0] and checks the file.
func mustLoad(t *testing.T, in string, args ...string) string {
	t.Helper()
	r := io.Reader(strings.NewReader(in))
	if len(args) == 2 {
		f, err := os.Open(args[1])
		must(t, err)
		defer f.Close()
		r = f
	}
	st, err := Load(args[0], r)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	db, err := Open(args[0], &Options{MustExist: true, ReadOnly: true})
	must(t, err)
	defer db.Close()
	if err := db.Check(); err != nil {
		t.Fatalf("check: %v", err)
	}
	return fmt.Sprintf("ok: %d tables, %d records\n", st.Tables, st.Records)
}

func noFile(t *testing.T, path string) {
	t.Helper()
	for _, p := range []string{path, path + ".tmp", path + ".load"} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: it must not be there (%v)", p, err)
		}
	}
}

func randValue(rng *rand.Rand, f Field) any {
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
	case Int64:
		return []int64{0, -1, math.MaxInt64, math.MinInt64, 1<<53 + 1, 7, 8, int64(rng.Uint64())}[pick]
	case Uint64:
		return []uint64{0, 1, math.MaxUint64, 1<<63 + 1, 5, 6, 7, rng.Uint64()}[pick]
	case Float64:
		return []float64{0, math.Copysign(0, -1), math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64, math.SmallestNonzeroFloat64, rng.NormFloat64()}[pick]
	case Bool:
		return pick < 4
	case Bytes:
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
		db, err := Open(src, &Options{NoSync: true})
		must(t, err)
		names := []string{"table", "definition", "\"<ñ>\n", "fields"}
		for n, name := range names {
			d := Def{
				Name:   name,
				Fields: []Field{{Name: "id", Kind: Int64, Serial: true}},
				Key:    []KeyField{{Name: "id", Desc: rng.Intn(2) == 0}},
			}
			for i, k := range kinds {
				// Fields with the same names as those of the header.
				f := Field{Name: append(names[:3:3], "k3", "k4", "k5")[i], Kind: k, Nullable: rng.Intn(2) == 0}
				if rng.Intn(2) == 0 {
					f.Default = randValue(rng, f)
				}
				d.Fields = append(d.Fields, f)
			}
			d.Indexes = []Index{{Name: "i", Fields: []KeyField{{Name: "k5", Desc: true}, {Name: "table"}}}}
			must(t, db.Update(func(tx *Tx) error {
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
	if lines := strings.SplitAfterN(got, "\n", 3); lines[2] != want+`{"end":{"tables":1,"records":3}}`+"\n" {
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
			if got := loadErr(c.in, p); !strings.Contains(got, c.want) || c.want == "" {
				t.Errorf("%.80q: %q, want %q", c.in[max(0, len(c.in)-80):], got, c.want)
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
	for _, other := range []string{path + ".load", path + ".tmp"} { // that of Load, that of CopyTo
		must(t, os.WriteFile(other, []byte("mine"), 0o600))
		if got := loadErr(header, path); !strings.Contains(got, "already exists") && !strings.Contains(got, "halfway") {
			t.Fatal(got)
		}
		if b, _ := os.ReadFile(other); string(b) != "mine" {
			t.Fatalf("%q", b)
		}
		must(t, os.Remove(other))
		noFile(t, path)
	}
	must(t, os.WriteFile(path, []byte("not goisam"), 0o600))
	if got := loadErr(header, path); !strings.Contains(got, "corrupt") {
		t.Fatal(got)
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
	if got := dumpOf(t, path); got != `{"dump":{"format":1}}`+"\n"+in+`{"end":{"tables":1,"records":1}}`+"\n" {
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
		Tables[tree]
		Nodes *Store[Node] `goisam:"nodes"`
		Zones *Store[Zone] `goisam:"zones"`
	}
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "a.db"), filepath.Join(dir, "b.db")
	db, err := Open(src, nil)
	must(t, err)
	a, err := OpenAll[tree](db)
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
	header := strings.SplitN(want, "\n", 3)[1]
	more := header + "\n" + `{"id":8,"parent":9,"z":"s"}` + "\n" + header + "\n" + `{"id":9,"z":"s"}` + "\n"
	zones := want[strings.Index(want, `{"table":"zones"`):]
	zones, _, _ = strings.Cut(zones, "\n")
	if got := loadErr(more, dst); !strings.Contains(got, "does not exist") {
		t.Fatal(got)
	}
	if got := dumpOf(t, dst); got != want {
		t.Fatal("it was left half done")
	}
	mustLoad(t, more+zones+"\n"+`{"id":"s"}`, dst)
	if got := dumpOf(t, dst); strings.Count(got, `"ref"`) != 2 || strings.Count(got, "\n") != 10 {
		t.Fatal(got)
	}
	// A single table cannot be loaded without the other one.
	nodes := dumpOf(t, src, "nodes")
	other := filepath.Join(dir, "c.db")
	if loadErr(nodes, other) == "" {
		t.Fatal("table zones is missing")
	}
	noFile(t, other)
}

// FuzzLoad loads any text. It must give an error and never panic or hang; if it
// loads, the file must be correct, and dumping and loading it again must give the
// same. In a file that exists, an error must leave it as it was.
//
//	go test -run xxx -fuzz FuzzLoad -fuzztime 5m
func FuzzLoad(f *testing.F) {
	dir := f.TempDir()
	base := filepath.Join(dir, "base.db")
	if err := os.WriteFile(base, fuzzBase(f), 0o600); err != nil {
		f.Fatal(err)
	}
	db, err := Open(base, &Options{MustExist: true, ReadOnly: true})
	if err != nil {
		f.Fatal(err)
	}
	var all strings.Builder
	if err := db.Dump(&all); err != nil {
		f.Fatal(err)
	}
	db.Close()
	before := all.String()
	f.Add(before)
	for _, line := range strings.SplitAfter(before, "\n") {
		f.Add(line)
	}
	f.Add(header + "\n" + `{"name":"Anna"}` + "\n" + `{"age":3,"name":"Biel","id":10}`)
	f.Add(`{"table":"t","definition":{"fields":[{"name":"a","type":"float64","default":"NaN"},{"name":"b","type":"string","nullable":true,"ref":"t"}],"key":[{"field":"a","desc":true}],"indexes":[{"name":"b","fields":[{"field":"b","text":true}],"unique":true}]},"last_serial":2}` + "\n" + `{"a":"-Inf","b":{"base64":"/w=="}}`)

	f.Fuzz(func(t *testing.T, in string) {
		if len(in) > 1<<16 {
			return
		}
		hang := time.AfterFunc(20*time.Second, func() { panic("it does not finish") })
		defer hang.Stop()
		dir := t.TempDir()
		path := filepath.Join(dir, "new.db")
		if _, err := Load(path, strings.NewReader(in)); err != nil {
			noFile(t, path)
		} else {
			once := dumpOf(t, path)
			if out := dumpOf(t, path); out != once {
				t.Fatal("two dumps are not the same")
			}
			db, err := Open(path, &Options{MustExist: true, ReadOnly: true})
			must(t, err)
			err = db.Check()
			db.Close()
			if err != nil {
				t.Fatal(err)
			}
			again := filepath.Join(dir, "again.db")
			if _, err := Load(again, strings.NewReader(once)); err != nil {
				t.Fatalf("what Load made cannot be loaded again: %v\n%.2000s", err, once)
			}
			if got := dumpOf(t, again); got != once {
				t.Fatalf("it is not the same:\n%.2000s\n---\n%.2000s", once, got)
			}
		}

		// In a file that exists: everything or nothing.
		existing := filepath.Join(dir, "existing.db")
		b, err := os.ReadFile(base)
		must(t, err)
		must(t, os.WriteFile(existing, b, 0o600))
		if _, err := Load(existing, strings.NewReader(in)); err != nil {
			if got := dumpOf(t, existing); got != before {
				t.Fatalf("a failed load changed the file: %v", err)
			}
		}
		db, err := Open(existing, &Options{MustExist: true, ReadOnly: true})
		must(t, err)
		defer db.Close()
		if err := db.Check(); err != nil {
			t.Fatal(err)
		}
	})
}

// A dump cut at any line, or with the counts changed, does not load.
func TestLoadCutDump(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.db")
	must(t, os.WriteFile(src, fuzzBase(t), 0o600))
	full := dumpOf(t, src)
	lines := strings.SplitAfter(full, "\n")
	lines = lines[:len(lines)-1] // after the last "\n"
	if !strings.HasPrefix(lines[len(lines)-1], `{"end":{"tables":`) {
		t.Fatal(lines[len(lines)-1])
	}
	dir := t.TempDir()
	for n := 1; n < len(lines); n++ {
		in := strings.Join(lines[:n], "")
		path := filepath.Join(dir, fmt.Sprint(n, ".db"))
		if got := loadErr(in, path); !strings.Contains(got, "incomplete") && !strings.Contains(got, "no tables") {
			t.Fatalf("%d lines: %q", n, got)
		}
		noFile(t, path)
		// Also cut in the middle of the last line.
		if got := loadErr(in[:len(in)-2], path); got == "" {
			t.Fatalf("%d lines and a half: it loaded", n)
		}
		noFile(t, path)
	}
	last := lines[len(lines)-1]
	for _, bad := range []string{
		strings.Replace(last, `"records":`, `"records":1`, 1),
		strings.Replace(last, `"tables":`, `"tables":1`, 1),
	} {
		if got := loadErr(strings.Join(lines[:len(lines)-1], "")+bad, filepath.Join(dir, "x.db")); !strings.Contains(got, "incomplete") {
			t.Fatal(got)
		}
	}
	// Two dumps one after the other load as one.
	path := filepath.Join(dir, "two.db")
	b := filepath.Join(t.TempDir(), "b.db")
	mustLoad(t, `{"dump":{"format":1}}`+"\n"+header+"\n"+`{"name":"Anna"}`+"\n"+`{"end":{"tables":1,"records":1}}`, b)
	st, err := Load(path, strings.NewReader(full+dumpOf(t, b)))
	if err != nil || st.Records != strings.Count(full, "\n")-strings.Count(full, `{"table":`)-2+1 {
		t.Fatal(st, err)
	}
}

func TestLoadMarks(t *testing.T) {
	start, end := `{"dump":{"format":1}}`, `{"end":{"tables":1,"records":1}}`
	body := header + "\n" + `{"name":"Anna"}` + "\n"
	for _, c := range []struct{ in, want string }{
		{end, "has no"},
		{body + end, "has no"},
		{start + "\n" + start + "\n" + body + end, "line 2: the dump before is incomplete"},
		{start + "\n" + body + start + "\n" + body + end, "line 4: the dump before is incomplete"},
		{start + "\n" + body, "line 4: the dump is incomplete"},
		{`{"dump":{"format":2}}` + "\n" + body + end, "newer goisam"},
		{`{"dump":{"format":1,"x":1}}` + "\n" + body + end, "unknown field"},
		{start + "\n" + body + `{"end":{"tables":1,"records":1,"x":1}}`, "unknown field"},
		{start + "\n" + body + end + "\n" + `{"name":"Biel"}`, "must come before the first record"},
	} {
		path := filepath.Join(t.TempDir(), "x.db")
		if got := loadErr(c.in, path); !strings.Contains(got, c.want) {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
		noFile(t, path)
	}
	// Records of tables with one field called dump or end are not marks.
	in := `{"table":"end","definition":{"fields":[{"name":"end","type":"string"}],"key":[{"field":"end"}]}}
{"end":{"base64":"/w=="}}
{"end":"x"}
{"table":"dump","definition":{"fields":[{"name":"dump","type":"bytes"}],"key":[{"field":"dump"}]}}
{"dump":"AQI="}
`
	path := filepath.Join(t.TempDir(), "x.db")
	if out := mustLoad(t, in, path); out != "ok: 2 tables, 3 records\n" {
		t.Fatal(out)
	}
	again := filepath.Join(t.TempDir(), "y.db")
	want := dumpOf(t, path)
	mustLoad(t, want, again)
	if got := dumpOf(t, again); got != want {
		t.Fatal(got)
	}
}

// A new file comes out compact: loading in the order of the key leaves the
// pages half full.
func TestLoadCompacts(t *testing.T) {
	dir := t.TempDir()
	var in strings.Builder
	in.WriteString(header + "\n")
	for i := range 20000 {
		fmt.Fprintf(&in, `{"name":"name %08d","age":%d}`+"\n", i, i)
	}
	path := filepath.Join(dir, "a.db")
	mustLoad(t, in.String(), path)
	db, err := Open(path, &Options{MustExist: true})
	must(t, err)
	loaded := db.Stats().NumPages
	compact := filepath.Join(dir, "c.db")
	must(t, db.CopyTo(compact))
	must(t, db.Close())
	c, err := Open(compact, &Options{MustExist: true, ReadOnly: true})
	must(t, err)
	defer c.Close()
	if want := c.Stats().NumPages; loaded != want {
		t.Fatalf("%d pages, compact %d", loaded, want)
	}
}
