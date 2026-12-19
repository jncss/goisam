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
	ID    int64     `goisam:"id,key,serial"`
	Nom   string    `goisam:"nom,index:text"`
	Zona  *int      `goisam:"zona"`
	Alta  time.Time `goisam:"alta,index=zona_alta:2:desc"`
	Lloc  string    `goisam:"lloc,index=zona_alta:1"`
	Saldo float64   `goisam:"saldo"`
	Foto  []byte    `goisam:"foto"`
}

type showLinia struct {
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
	ls, err := goisam.OpenStore[showLinia](db, "linies")
	must(err)
	zona := 7
	day := func(n int) time.Time { return time.Date(2026, 1, n, 10, 30, 0, 0, time.UTC) }
	must(cs.Insert(
		&showClient{Nom: "Àngela", Zona: &zona, Alta: day(3), Lloc: "Vic", Saldo: 1.5, Foto: []byte{1, 255}},
		&showClient{Nom: "angela", Alta: day(1), Lloc: "Olot", Saldo: -20},
		&showClient{Nom: "Pere\n\x1b[31m", Alta: day(2), Lloc: "Vic"},
		&showClient{Nom: strings.Repeat("ç", 50), Lloc: "NULL"},
	))
	must(ls.Insert(&showLinia{1, 1, true}, &showLinia{1, 2, false}, &showLinia{2, 1, true}))
	return path
}

func TestShow(t *testing.T) {
	path := showFile(t)
	long := strings.Repeat("ç", 39) + "…"
	for _, c := range []struct{ args, want string }{
		{"", `
clients: 4 registres
  id         int64    clau, serial (últim: 4)
  nom        string
  zona       int64    admet NULL
  alta       int64
  lloc       string
  saldo      float64
  foto       bytes
  nom        índex    nom (text)
  zona_alta  índex    lloc, alta (desc)

linies: 3 registres
  client  int64  clau 1, ref clients en cascada
  n       int64  clau 2 desc
  ok      bool
`},
		{"linies", `
client  n  ok
──────  ─  ─────
     1  2  false
     1  1  true
     2  1  true

3 registres
`},
		{"linies -r -n 1", `
client  n  ok
──────  ─  ────
     2  1  true

1 registre; n'hi ha més (-n 0 per veure'ls tots)
`},
		{"-n 1 linies client=2", `
client  n  ok
──────  ─  ────
     2  1  true

1 registre
`},
		{"linies client=1 ok=false", `
client  n  ok
──────  ─  ─────
     1  2  false

1 registre
`},
		{"linies client=9", "\ncap registre\n"},
		{"clients id=1 -t alta", `
id     1
nom    Àngela
zona   7
alta   2026-01-03 10:30:00
lloc   Vic
saldo  1.5
foto   0x01ff
`},
		{"clients id=3", `
id     3
nom    Pere\n\x1b[31m
zona   NULL
alta   1767349800000000
lloc   Vic
saldo  0
foto   0x
`},
		{"clients id=3 lloc=Olot", "\ncap registre\n"},
		{"clients lloc=NULL", `
id  nom                                       zona                alta  lloc    saldo  foto
──  ────────────────────────────────────────  ────  ──────────────────  ──────  ─────  ────
 4  ` + long + `  NULL  -62135596800000000  "NULL"      0  0x

1 registre
`},
	} {
		code, out, errOut := exec(append([]string{"show", path}, strings.Fields(c.args)...)...)
		if code != 0 || errOut != "" || "\n"+out != c.want {
			t.Errorf("show %s: %d %s\n%s\nvolia%s", c.args, code, errOut, out, c.want)
		}
	}
}

// ids retorna la primera columna.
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
		{"1", []string{"nom=Àngela"}}, // l'índex de text també troba angela
		{"1 2", []string{"nom~ANGE"}},
		{"1 2 3", []string{"nom~e"}},
		{"2 3 4", []string{"zona=NULL"}},
		{"1", []string{"zona~7"}},
		{"", []string{"zona~null"}},
		{"1 3", []string{"lloc=Vic"}}, // per l'índex, la data més nova primer
		{"3 1", []string{"lloc=Vic", "-r"}},
		{"3", []string{"-t", "alta", "lloc=Vic", "alta=2026-01-02 10:30"}},
		{"3", []string{"-t", "alta", "alta~2026-01-02"}},
		{"", []string{"-t", "alta", "alta=2026-01-02"}},
		{"4 2 1 3", []string{"-i", "zona_alta"}},
		{"3 1 2 4", []string{"-i", "zona_alta", "-r"}},
		{"1", []string{"-i", "zona_alta", "id~1", "lloc~i"}},
		{"2", []string{"saldo=-20"}},
		{"1", []string{"foto=0x01FF"}},
		{"2 3 4", []string{"foto="}},
		{"", []string{"foto=00"}},
		{"1 2", []string{"-n", "2"}},
		{"1 2 3 4", []string{"-n", "0"}},
	} {
		if got := showIDs2(t, path, c.args); got != c.want {
			t.Errorf("%q: %q, volia %q", c.args, got, c.want)
		}
	}
}

func showIDs2(t *testing.T, path string, args []string) string {
	t.Helper()
	if _, out, _ := exec(append([]string{"show", path, "clients"}, args...)...); out == "cap registre\n" {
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
		{2, "falta el fitxer", nil},
		{2, "", []string{"-n", "x", path, "clients"}},
		{2, "negatiu", []string{"-n", "-1", path, "clients"}},
		{2, "opcions", []string{path, "-r"}},
		{2, "Ús:", []string{"-h"}},
		{1, "no existeix", []string{path, "res"}},
		{1, `cap camp "x"`, []string{path, "clients", "x=1"}},
		{1, "condició", []string{path, "clients", "id"}},
		{1, "int64", []string{path, "clients", "id=a"}},
		{1, "NULL", []string{path, "clients", "id=NULL"}},
		{1, "2026-12-31", []string{path, "clients", "-t", "alta", "alta=ahir"}},
		{1, "-t", []string{path, "clients", "-t", "nom"}},
		{1, "-t", []string{path, "clients", "-t", "x"}},
		{1, "índex", []string{path, "clients", "-i", "x"}},
		{1, "", []string{path + "x"}},
	} {
		code, out, errOut := exec(append([]string{"show"}, c.args...)...)
		if code != c.code || out != "" || !strings.Contains(errOut, c.text) || errOut == "" {
			t.Errorf("%q: %d %q %q", c.args, code, out, errOut)
		}
	}
}

// Amb molts registres no s'espera a tenir-los tots, i no se'n perd cap.
func TestShowManyRows(t *testing.T) {
	defer func(n int) { showSample = n }(showSample)
	showSample = 10
	path := filepath.Join(t.TempDir(), "m.db")
	db, err := goisam.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := goisam.OpenStore[showLinia2](db, "t")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{9, 10, 11, 35} {
		var recs []*showLinia2
		var want []string
		for i := range n {
			recs = append(recs, &showLinia2{int64(i)})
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
		if s, err = goisam.OpenStore[showLinia2](db, "t"); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
}

type showLinia2 struct {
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
			t.Errorf("%q amb %q: %s, volia %s", c.index, c.known, got, c.want)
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

// Sigui quin sigui l'índex que es tria, els registres han de ser els mateixos que
// mirant-los tots.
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
			} else if len(f) == 2 && f[0] == "id" { // un registre sencer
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
		// Cada condició per separat i recorrent un índex que no hi ajuda.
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
			t.Fatalf("%q: %v, volia %v", conds, got, want)
		}
		some += min(1, len(want))
	}
	if some < 100 {
		t.Fatal("gairebé cap cerca no troba res: ", some)
	}
}
