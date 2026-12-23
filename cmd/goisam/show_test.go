package main

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jncss/goisam"
)

type showClient struct {
	ID      int64     `goisam:"id,key,serial"`
	Name    string    `goisam:"name,index:text"`
	Zone    *int      `goisam:"zone"`
	Since   time.Time `goisam:"since,index=place_since:2:desc"`
	Place   string    `goisam:"place,index=place_since:1"`
	Balance float64   `goisam:"balance"`
	Photo   []byte    `goisam:"photo"`
}

type showLine struct {
	Client int64 `goisam:"client,key:1,ref=clients:cascade"`
	N      int64 `goisam:"n,key:2:desc"`
	Ok     bool  `goisam:"ok"`
}

func showFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.db")
	db, err := goisam.Open(path, nil)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	defer db.Close()
	cs, err := goisam.OpenStore[showClient](db, "clients")
	must(err)
	ls, err := goisam.OpenStore[showLine](db, "lines")
	must(err)
	zone := 7
	day := func(n int) time.Time { return time.Date(2026, 1, n, 10, 30, 0, 0, time.UTC) }
	must(cs.Insert(
		&showClient{Name: "Àngela", Zone: &zone, Since: day(3), Place: "Vic", Balance: 1.5, Photo: []byte{1, 255}},
		&showClient{Name: "angela", Since: day(1), Place: "Olot", Balance: -20},
		&showClient{Name: "Pere\n\x1b[31m", Since: day(2), Place: "Vic"},
		&showClient{Name: strings.Repeat("ç", 50), Place: "NULL"},
	))
	must(ls.Insert(&showLine{1, 1, true}, &showLine{1, 2, false}, &showLine{2, 1, true}))
	return path
}

func TestShow(t *testing.T) {
	path := showFile(t)
	long := strings.Repeat("ç", 39) + "…"
	for _, c := range []struct{ args, want string }{
		{"", `
clients: 4 records
  id           int64    key, serial (last: 4)
  name         string
  zone         int64    allows NULL
  since        int64    date
  place        string
  balance      float64
  photo        bytes
  name         index    name (text)
  place_since  index    place, since (desc)

lines: 3 records
  client  int64  key 1, ref clients cascade
  n       int64  key 2 desc
  ok      bool
`},
		{"lines", `
client  n  ok
──────  ─  ─────
     1  2  false
     1  1  true
     2  1  true

3 records
`},
		{"lines -r -n 1", `
client  n  ok
──────  ─  ────
     2  1  true

1 record; there are more (-n 0 to see them all)
`},
		{"-n 1 lines client=2", `
client  n  ok
──────  ─  ────
     2  1  true

1 record
`},
		{"lines client=1 ok=false", `
client  n  ok
──────  ─  ─────
     1  2  false

1 record
`},
		{"lines client=9", "\nno records\n"},
		{"clients id=1 -t since", `
id       1
name     Àngela
zone     7
since    2026-01-03 10:30:00
place    Vic
balance  1.5
photo    0x01ff
`},
		{"clients id=3", `
id       3
name     Pere\n\x1b[31m
zone     NULL
since    2026-01-02 10:30:00
place    Vic
balance  0
photo    0x
`},
		{"clients id=3 place=Olot", "\nno records\n"},
		{"clients place=NULL", `
id  name                                      zone                since  place   balance  photo
──  ────────────────────────────────────────  ────  ───────────────────  ──────  ───────  ─────
 4  ` + long + `  NULL  0001-01-01 00:00:00  "NULL"        0  0x

1 record
`},
	} {
		code, out, errOut := exec(append([]string{"show", path}, strings.Fields(c.args)...)...)
		if code != 0 || errOut != "" || "\n"+out != c.want {
			t.Errorf("show %s: %d %s\n%s\nwant%s", c.args, code, errOut, out, c.want)
		}
	}
}

// showIDs returns the first column.
func showIDs(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errOut := exec(append([]string{"show"}, args...)...)
	if code != 0 {
		t.Fatal(args, errOut)
	}
	var ids []string
	for _, l := range strings.Split(out, "\n")[2:] {
		if l == "" {
			break
		}
		ids = append(ids, strings.Fields(l)[0])
	}
	return strings.Join(ids, " ")
}

func TestShowConditions(t *testing.T) {
	path := showFile(t)
	for _, c := range []struct {
		want string
		args []string
	}{
		{"1 2 3 4", nil},
		{"4 3 2 1", []string{"-r"}},
		{"1", []string{"name=Àngela"}}, // the text index also finds angela
		{"1 2", []string{"name~ANGE"}},
		{"1 2 3", []string{"name~e"}},
		{"2 3 4", []string{"zone=NULL"}},
		{"1", []string{"zone~7"}},
		{"", []string{"zone~null"}},
		{"1 3", []string{"place=Vic"}}, // because of the index, the newest date first
		{"3 1", []string{"place=Vic", "-r"}},
		{"3", []string{"-t", "since", "place=Vic", "since=2026-01-02 10:30"}},
		{"3", []string{"-t", "since", "since~2026-01-02"}},
		{"3", []string{"since~2026-01-02"}}, // the file already tells that it is a date
		{"3", []string{"place=Vic", "since=2026-01-02 10:30"}},
		{"", []string{"-t", "since", "since=2026-01-02"}},
		{"4 2 1 3", []string{"-i", "place_since"}},
		{"3 1 2 4", []string{"-i", "place_since", "-r"}},
		{"1", []string{"-i", "place_since", "id~1", "place~i"}},
		{"2", []string{"balance=-20"}},
		{"1", []string{"photo=0x01FF"}},
		{"2 3 4", []string{"photo="}},
		{"", []string{"photo=00"}},
		{"1 2", []string{"-n", "2"}},
		{"1 2 3 4", []string{"-n", "0"}},
	} {
		if got := showIDs2(t, path, c.args); got != c.want {
			t.Errorf("%q: %q, want %q", c.args, got, c.want)
		}
	}
}

func showIDs2(t *testing.T, path string, args []string) string {
	t.Helper()
	if _, out, _ := exec(append([]string{"show", path, "clients"}, args...)...); out == "no records\n" {
		return ""
	}
	return showIDs(t, append([]string{path, "clients"}, args...)...)
}

func TestShowErrors(t *testing.T) {
	path := showFile(t)
	for _, c := range []struct {
		code int
		text string
		args []string
	}{
		{2, "the file is missing", nil},
		{2, "", []string{"-n", "x", path, "clients"}},
		{2, "negative", []string{"-n", "-1", path, "clients"}},
		{2, "options", []string{path, "-r"}},
		{2, "Usage:", []string{"-h"}},
		{1, "does not exist", []string{path, "nothing"}},
		{1, `no field "x"`, []string{path, "clients", "x=1"}},
		{1, "condition", []string{path, "clients", "id"}},
		{1, "int64", []string{path, "clients", "id=a"}},
		{1, "NULL", []string{path, "clients", "id=NULL"}},
		{1, "2026-12-31", []string{path, "clients", "-t", "since", "since=yesterday"}},
		{1, "-t", []string{path, "clients", "-t", "name"}},
		{1, "-t", []string{path, "clients", "-t", "x"}},
		{1, "index", []string{path, "clients", "-i", "x"}},
		{1, "", []string{path + "x"}},
	} {
		code, out, errOut := exec(append([]string{"show"}, c.args...)...)
		if code != c.code || out != "" || !strings.Contains(errOut, c.text) || errOut == "" {
			t.Errorf("%q: %d %q %q", c.args, code, out, errOut)
		}
	}
}

// With many records it does not wait to have them all, and none is lost.
func TestShowManyRows(t *testing.T) {
	defer func(n int) { showSample = n }(showSample)
	showSample = 10
	path := filepath.Join(t.TempDir(), "m.db")
	db, err := goisam.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := goisam.OpenStore[showLine2](db, "t")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{9, 10, 11, 35} {
		var recs []*showLine2
		var want []string
		for i := range n {
			recs = append(recs, &showLine2{int64(i)})
			want = append(want, fmt.Sprint(i))
		}
		if _, err := s.By("").Delete(); err != nil {
			t.Fatal(err)
		}
		if err := s.Insert(recs...); err != nil {
			t.Fatal(err)
		}
		db.Close()
		if got := showIDs(t, path, "t", "-n", "0"); got != strings.Join(want, " ") {
			t.Errorf("%d: %s", n, got)
		}
		if db, err = goisam.Open(path, nil); err != nil {
			t.Fatal(err)
		}
		if s, err = goisam.OpenStore[showLine2](db, "t"); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
}

type showLine2 struct {
	ID int64 `goisam:"id,key"`
}

func TestChooseKey(t *testing.T) {
	key := func(names ...string) (out []goisam.KeyField) {
		for _, n := range names {
			out = append(out, goisam.KeyField{Name: n})
		}
		return out
	}
	d := goisam.Def{Key: key("a", "b"), Indexes: []goisam.Index{
		{Name: "c", Fields: key("c")}, {Name: "cd", Fields: key("c", "d")}, {Name: "bcd", Fields: key("b", "c", "d")}}}
	for _, c := range []struct{ index, known, want string }{
		{"", "", " []"},
		{"", "d", " []"},
		{"", "a", " [a]"},
		{"", "ac", " [a]"},
		{"", "c", "c [c]"},
		{"", "acd", "cd [c d]"},
		{"", "abcd", "bcd [b c d]"},
		{"c", "abcd", "c [c]"},
		{"c", "abd", "c []"},
	} {
		equal := map[string]any{}
		for _, r := range c.known {
			equal[string(r)] = string(r)
		}
		index, vals := chooseKey(d, c.index, equal)
		if got := fmt.Sprint(index, " ", vals); got != c.want {
			t.Errorf("%q with %q: %s, want %s", c.index, c.known, got, c.want)
		}
	}
}

type showRandom struct {
	ID int64    `goisam:"id,key"`
	S  *string  `goisam:"s,index=t:text,index=sf:1:desc"`
	F  float64  `goisam:"f,index=sf:2,index=fb:1:desc"`
	B  []byte   `goisam:"b,index=fb:2"`
	U  *uint8   `goisam:"u,index=ui:1:desc"`
	I  int64    `goisam:"i,index=ui:2"`
	L  bool     `goisam:"l,index=li:1"`
	I2 *float32 `goisam:"i2,index=li:2"`
}

// Whichever index is chosen, the records must be the same as when looking at
// them all.
func TestShowRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	path := filepath.Join(t.TempDir(), "r.db")
	db, err := goisam.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := goisam.OpenStore[showRandom](db, "t")
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{"", "Anna", "anna", "ÀNNA", "ann", "NULL", "a=b~c", "x y"}
	for i := range 300 {
		r := &showRandom{ID: int64(i), F: float64(rng.Intn(4))/2 - 0.5, B: make([]byte, rng.Intn(3)), I: int64(rng.Intn(4) - 2), L: rng.Intn(2) == 0}
		if rng.Intn(4) > 0 {
			r.S = &texts[rng.Intn(len(texts))]
		}
		if rng.Intn(4) > 0 {
			u, f := uint8(rng.Intn(3)), float32(rng.Intn(2))
			r.U, r.I2 = &u, &f
		}
		if err := s.Insert(r); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	values := map[string][]string{"s": append(texts, "NULL", "zzz"), "f": {"-0.5", "0", "0.5", "1", "NaN"}, "b": {"", "00", "0x0000", "01"},
		"u": {"0", "1", "2", "NULL"}, "i": {"-2", "-1", "0", "1"}, "l": {"true", "false"}, "i2": {"0", "1", "NULL"}, "id": {"7", "8", "999"}}
	fields := []string{"s", "f", "b", "u", "i", "l", "i2", "id"}
	ids := func(args []string) []string {
		code, out, errOut := exec(append([]string{"show", path, "t", "-n", "0"}, args...)...)
		if code != 0 {
			t.Fatal(args, errOut)
		}
		var ids []string
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Fields(l); len(f) > 5 && f[0][0] >= '0' && f[0][0] <= '9' {
				ids = append(ids, f[0])
			} else if len(f) == 2 && f[0] == "id" { // a full record
				ids = append(ids, f[1])
			}
		}
		slices.Sort(ids)
		return ids
	}
	some := 0
	for range 500 {
		var conds, slow []string
		for _, i := range rng.Perm(len(fields))[:1+rng.Intn(3)] {
			f := fields[i]
			conds = append(conds, f+"="+values[f][rng.Intn(len(values[f]))])
		}
		// Each condition separately and walking an index that does not help with it.
		want := ids(nil)
		for _, c := range conds {
			index := "t"
			if strings.HasPrefix(c, "s=") {
				index = "li"
			}
			slow = ids([]string{"-i", index, c})
			want = slices.DeleteFunc(want, func(id string) bool { return !slices.Contains(slow, id) })
		}
		if rng.Intn(2) == 0 {
			conds = append(conds, "-r")
		}
		if got := ids(conds); !slices.Equal(got, want) {
			t.Fatalf("%q: %v, want %v", conds, got, want)
		}
		some += min(1, len(want))
	}
	if some < 100 {
		t.Fatal("almost no search finds anything: ", some)
	}
}
