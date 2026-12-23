package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jncss/goisam"
	"github.com/jncss/goisam/internal/btree"
	"github.com/jncss/goisam/internal/pager"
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
			Name:   "empty",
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
	code := run(context.Background(), args, strings.NewReader(in), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestDump(t *testing.T) {
	path := makeFile(t)
	tableT := `{"table":"t","definition":{"fields":[{"name":"z","type":"int64","serial":true},{"name":"a","type":"string","nullable":true},{"name":"f","type":"float64"},{"name":"b","type":"bytes"}],"key":[{"field":"z","desc":true}],"indexes":[{"name":"i","fields":[{"field":"a"}],"unique":true}]},"last_serial":9223372036854775807}
{"z":9223372036854775807,"a":"\u003cé\"\n","f":1.5,"b":"AQI="}
{"z":2,"a":null,"f":"-Inf","b":""}
{"z":1,"a":{"base64":"/w=="},"f":"NaN","b":""}
`
	empty := `{"table":"empty","definition":{"fields":[{"name":"k","type":"bool"}],"key":[{"field":"k"}]}}` + "\n"
	start := `{"dump":{"format":1}}` + "\n"
	if code, out, errOut := exec("dump", path); code != 0 || out != start+empty+tableT+`{"end":{"tables":2,"records":3}}`+"\n" || errOut != "" {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	if code, out, _ := exec("dump", path, "t"); code != 0 || out != start+tableT+`{"end":{"tables":1,"records":3}}`+"\n" {
		t.Fatalf("%d\n%s", code, out)
	}
	if code, out, errOut := exec("dump", path, "nothing"); code != 1 || out != "" || !strings.Contains(errOut, "does not exist") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

func TestCheck(t *testing.T) {
	path := makeFile(t)
	if code, out, errOut := exec("check", path); code != 0 || !strings.HasPrefix(out, "ok: 2 tables") {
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
	if code, out, errOut := exec("check", path); code != 1 || out != "" || !strings.Contains(errOut, "corrupt") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

func TestCompact(t *testing.T) {
	path := makeFile(t)
	dst := filepath.Join(t.TempDir(), "new.db")
	if code, out, errOut := exec("compact", path, dst); code != 0 || !strings.HasPrefix(out, "ok: from ") || errOut != "" {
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

// An index that does not match is copied as it is: the check must detect it.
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
	m["Indexes"].([]any)[0].(map[string]any)["Root"] = 0 // empty index
	m["Serial"] = json.Number("9223372036854775807")     // any reads it as a float64
	if def, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(cat.Put([]byte("t"), def), w.SetRoot(cat.Root()), w.Commit(), p.Close()); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := exec("compact", path, filepath.Join(t.TempDir(), "n")); code != 1 || out != "" || !strings.Contains(errOut, "is not correct") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

// The tool must be able to open a file that a program has in shared mode.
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
		t.Fatal("the file must not be created")
	}
	for _, args := range [][]string{{}, {"check"}, {"nothing", "x"}, {"check", "a", "b"}, {"dump", "a", "b", "c"}, {"compact", "a"}, {"drop", "a"}, {"clear", "a"}, {"rename", "a", "b"}, {"rename", "a", "b", "c", "d"}, {"load"}, {"load", "a", "b", "c"}, {"compact", "a", "b", "c"}, {"restore", "a"}} {
		if code, _, errOut := exec(args...); code != 2 || errOut != usage {
			t.Fatal(args, code)
		}
	}
}

func TestBackup(t *testing.T) {
	path, dir := makeFile(t), t.TempDir()
	for range 3 {
		code, out, errOut := exec("backup", path, dir, "2")
		name := strings.TrimSpace(strings.TrimPrefix(out, "ok:"))
		if code != 0 || errOut != "" || filepath.Dir(name) != dir {
			t.Fatalf("%d\n%s\n%s", code, out, errOut)
		}
		_, a, _ := exec("dump", path)
		back := filepath.Join(t.TempDir(), "back.db")
		if code, out, errOut := exec("restore", name, back); code != 0 || out != "ok: "+back+"\n" || errOut != "" {
			t.Fatal(code, out, errOut)
		}
		if _, b, _ := exec("dump", back); a != b {
			t.Fatalf("%s\n%s", a, b)
		}
		if code, out, errOut := exec("restore", name, path); code != 1 || out != "" || errOut == "" {
			t.Fatal("it has overwritten the file: ", code, out, errOut)
		}
	}
	if es, err := os.ReadDir(dir); err != nil || len(es) != 2 {
		t.Fatal(es, err)
	}
	if code, _, _ := exec("backup", path, dir); code != 0 { // without n, it deletes none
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
		t.Skip("this system does not lock files")
	}
	for _, args := range [][]string{{"backup", path, dir}, {"show", path}, {"check", path}, {"dump", path}, {"load", path}} {
		if code, _, errOut := exec(args...); code != 1 || !strings.Contains(errOut, "Options.Shared") {
			t.Fatal(args, code, errOut)
		}
	}
}

type parent struct {
	ID int64 `goisam:"id,key"`
}

type child struct {
	ID     int64 `goisam:"id,key"`
	Parent int64 `goisam:"parent,index,ref=parents"`
}

func TestDrop(t *testing.T) {
	path := makeFile(t)
	db, err := goisam.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	parents, err := goisam.OpenStore[parent](db, "parents")
	if err != nil {
		t.Fatal(err)
	}
	children, err := goisam.OpenStore[child](db, "children")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(parents.Insert(&parent{1}, &parent{2}), children.Insert(&child{1, 1}), db.Close()); err != nil {
		t.Fatal(err)
	}
	tables := func() string {
		_, out, _ := exec("show", path)
		var names []string
		for _, l := range strings.Split(out, "\n") {
			for _, name := range []string{"children", "empty", "parents", "t"} {
				if strings.HasPrefix(l, name+" ") || strings.HasPrefix(l, name+":") || l == name {
					names = append(names, name)
				}
			}
		}
		return strings.Join(names, " ")
	}
	all := tables()
	if !strings.Contains(all, "children") || !strings.Contains(all, "parents") {
		t.Fatalf("show does not list the tables as expected: %q", all)
	}
	for _, args := range [][]string{
		{"parents"},      // children refers to it
		{"t", "parents"}, // all or none
		{"t", "nothing"}, // it does not exist
		{"t", "t"},       // twice
	} {
		code, out, errOut := exec(append([]string{"drop", path}, args...)...)
		if code != 1 || out != "" || errOut == "" {
			t.Fatalf("%v: %d %q %q", args, code, out, errOut)
		}
		if got := tables(); got != all {
			t.Fatalf("%v: %q, want %q", args, got, all)
		}
	}
	code, out, errOut := exec("drop", path, "parents", "children", "empty")
	if want := "dropped: children (1 record)\ndropped: empty (0 records)\ndropped: parents (2 records)\n"; code != 0 || errOut != "" || out != want {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	if got := tables(); got != "t" {
		t.Fatal(got)
	}
	if code, out, _ := exec("check", path); code != 0 || !strings.HasPrefix(out, "ok: 1 table,") {
		t.Fatal(code, out)
	}
}

func TestRename(t *testing.T) {
	path := makeFile(t)
	code, out, errOut := exec("rename", path, "t", "u")
	if code != 0 || out != "renamed: t to u\n" || errOut != "" {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	if code, out, _ := exec("dump", path, "u"); code != 0 || !strings.Contains(out, "\n"+`{"table":"u",`) || strings.Count(out, "\n") != 6 {
		t.Fatal(code, out)
	}
	for _, args := range [][]string{{"t", "v"}, {"u", "empty"}, {"u", ""}} {
		if code, _, errOut := exec(append([]string{"rename", path}, args...)...); code != 1 || errOut == "" {
			t.Fatal(args, code)
		}
	}
	if code, _, _ := exec("check", path); code != 0 {
		t.Fatal(code)
	}
}

// The commands that only read work on a file that cannot be written.
func TestReadOnlyFile(t *testing.T) {
	path := makeFile(t)
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o600) })
	dir := t.TempDir()
	for _, args := range [][]string{{"show", path}, {"show", path, "t"}, {"check", path}, {"dump", path}, {"compact", path, filepath.Join(dir, "c.db")}, {"backup", path, dir}} {
		if code, _, errOut := exec(args...); code != 0 {
			t.Fatal(args, code, errOut)
		}
	}
	if code, _, _ := exec("drop", path, "t"); code != 1 {
		t.Fatal("drop on a file that cannot be written", code)
	}
}

func TestClear(t *testing.T) {
	path := makeFile(t)
	db, err := goisam.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	parents, err := goisam.OpenStore[parent](db, "parents")
	if err != nil {
		t.Fatal(err)
	}
	children, err := goisam.OpenStore[child](db, "children")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(parents.Insert(&parent{1}, &parent{2}), children.Insert(&child{1, 1}), db.Close()); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := exec("clear", path, "parents"); code != 1 || out != "" || !strings.Contains(errOut, "refer") {
		t.Fatal(code, out, errOut)
	}
	code, out, errOut := exec("clear", path, "parents", "children", "t")
	if want := "cleared: children (1 record)\ncleared: t (3 records)\ncleared: parents (2 records)\n"; code != 0 || errOut != "" || out != want {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	if code, out, _ := exec("dump", path, "t"); code != 0 || strings.Count(out, "\n") != 3 {
		t.Fatal(code, out)
	}
	if code, _, _ := exec("check", path); code != 0 {
		t.Fatal(code)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// The tests of the loading itself are those of goisam.Load.
func TestLoad(t *testing.T) {
	src := makeFile(t)
	_, want, _ := exec("dump", src)
	dir := t.TempDir()
	input := filepath.Join(dir, "d.json")
	must(t, os.WriteFile(input, []byte(want), 0o600))

	dst := filepath.Join(dir, "a.db")
	if code, out, errOut := exec("load", dst, input); code != 0 || out != "ok: 2 tables, 3 records\n" || errOut != "" {
		t.Fatal(code, out, errOut)
	}
	if _, got, _ := exec("dump", dst); got != want {
		t.Fatalf("%s\n---\n%s", got, want)
	}
	dst = filepath.Join(dir, "b.db")
	if code, out, _ := execIn(want, "load", dst); code != 0 || out != "ok: 2 tables, 3 records\n" {
		t.Fatal(code, out)
	}
	if code, _, errOut := execIn(`{"name":"a"}`, "load", dst); code != 1 || !strings.HasPrefix(errOut, "goisam: loading ") || strings.Contains(errOut, "goisam: goisam:") {
		t.Fatal(code, errOut)
	}
	dst = filepath.Join(dir, "c.db")
	if code, _, _ := exec("load", dst, filepath.Join(dir, "no")); code != 1 {
		t.Fatal(code)
	}
	if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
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
	for _, p := range []string{path, path + ".tmp", path + ".load"} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: it must not be there (%v)", p, err)
		}
	}
}
