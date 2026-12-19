package table

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jncss/goisam/btree"
	"github.com/jncss/goisam/keyenc"
	"github.com/jncss/goisam/pager"
)

func newPager(t testing.TB, ps int) (*pager.Pager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	p, err := pager.Create(path, &pager.Options{PageSize: ps, NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, path
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t testing.TB, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("esperava %q, rebut %v", want, got)
	}
}

func begin(t testing.TB, p *pager.Pager) *Tx {
	t.Helper()
	tx, err := BeginWrite(p)
	must(t, err)
	t.Cleanup(func() { tx.Rollback() })
	return tx
}

func beginRead(t testing.TB, p *pager.Pager) *Tx {
	t.Helper()
	tx, err := BeginRead(p)
	must(t, err)
	t.Cleanup(func() { tx.Rollback() })
	return tx
}

func open(t testing.TB, tx *Tx, name string) *Table {
	t.Helper()
	tb, err := tx.Table(name)
	must(t, err)
	return tb
}

// checkFile comprova tot el fitxer i que no s'hagi perdut cap pàgina.
func checkFile(t testing.TB, p *pager.Pager) {
	t.Helper()
	tx, err := BeginRead(p)
	must(t, err)
	defer tx.Rollback()
	n := 0
	must(t, tx.Check(func(pager.PageID) { n++ }))
	st := p.Stats()
	if got := pager.MetaPages + n + st.FreePages + st.PendingPages + st.FreelistPages; got != int(st.NumPages) {
		t.Fatalf("pàgines perdudes: %d comptades de %d (%+v)", got, st.NumPages, st)
	}
}

func clients() Def {
	return Def{
		Name: "clients",
		Fields: []Field{
			{Name: "id", Kind: keyenc.Int64},
			{Name: "nom", Kind: keyenc.String},
			{Name: "ciutat", Kind: keyenc.String, Nullable: true},
			{Name: "nif", Kind: keyenc.String, Nullable: true},
		},
		Key: []KeyField{{Name: "id"}},
		Indexes: []Index{
			{Name: "ciutat", Fields: []KeyField{{Name: "ciutat"}, {Name: "nom", Desc: true}}},
			{Name: "nif", Fields: []KeyField{{Name: "nif"}}, Unique: true},
		},
	}
}

func clientsTable(t testing.TB, p *pager.Pager) (*Tx, *Table) {
	t.Helper()
	tx := begin(t, p)
	tb, err := tx.CreateTable(clients())
	must(t, err)
	must(t, tb.Insert(1, "Anna", "Girona", "A1"))
	must(t, tb.Insert(2, "Bernat", "Reus", "B2"))
	must(t, tb.Insert(3, "Carla", "Girona", nil))
	must(t, tb.Insert(4, "David", nil, nil))
	must(t, tb.Insert(5, "Emma", "Girona", "E5"))
	return tx, tb
}

// ids recorre un cursor i retorna el primer camp de cada registre.
func ids(t testing.TB, c *Cursor, ok bool, next func() bool, while func() bool) []int64 {
	t.Helper()
	var out []int64
	for ; ok && while(); ok = next() {
		row, err := c.Row()
		must(t, err)
		out = append(out, row[0].(int64))
	}
	must(t, c.Err())
	return out
}

func always() bool { return true }

func TestPersistAndReopen(t *testing.T) {
	p, path := newPager(t, 512)
	tx, _ := clientsTable(t, p)
	must(t, tx.Commit())
	checkFile(t, p)
	p.Close()
	p, err := pager.Open(path, nil)
	must(t, err)
	defer p.Close()
	tx = beginRead(t, p)
	defer tx.Rollback()
	if names, err := tx.Tables(); err != nil || !slices.Equal(names, []string{"clients"}) {
		t.Fatal(names, err)
	}
	tb := open(t, tx, "clients")
	row, err := tb.Get(3)
	if want := []any{int64(3), "Carla", "Girona", nil}; err != nil || !reflect.DeepEqual(row, want) {
		t.Fatal(row, err)
	}
	if d, err := tb.Def(); err != nil || !reflect.DeepEqual(d, clients()) {
		t.Fatalf("%+v, %v", d, err)
	}
	_, err = tb.Get(9)
	wantErr(t, err, ErrNotFound)
}

func TestWriteErrorsLeaveTableIntact(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, tb := clientsTable(t, p)
	long := strings.Repeat("x", 200)
	wantErr(t, tb.Insert(1, "Z", nil, nil), ErrDuplicate)
	wantErr(t, tb.Insert(9, "Z", "Vic", "A1"), ErrDuplicate) // índex únic
	wantErr(t, tb.Update(2, "Bernat", "Vic", "A1"), ErrDuplicate)
	wantErr(t, tb.Upsert(2, "Bernat", "Vic", "A1"), ErrDuplicate)
	wantErr(t, tb.Update(9, "Z", nil, nil), ErrNotFound)
	wantErr(t, tb.Insert(9, nil, nil, nil), ErrBadRow)
	wantErr(t, tb.Insert(9, "Z", nil), ErrBadRow)
	wantErr(t, tb.Insert("9", "Z", nil, nil), ErrBadRow)
	wantErr(t, tb.Insert(9, "Z", long, nil), btree.ErrKeyTooLarge)
	wantErr(t, tb.Insert(9, strings.Repeat("x", btree.MaxValue), nil, nil), btree.ErrValueTooLarge)
	wantErr(t, tb.Delete(9), ErrNotFound)
	wantErr(t, tb.Delete(), ErrBadRow)
	_, err := tb.Get(1, 2)
	wantErr(t, err, ErrBadRow)
	_, err = tb.Get("1")
	wantErr(t, err, keyenc.ErrType)
	must(t, tx.Check(nil))
	c, err := tb.Cursor("")
	must(t, err)
	if got := ids(t, c, c.First(), c.Next, always); !slices.Equal(got, []int64{1, 2, 3, 4, 5}) {
		t.Fatal(got)
	}
	must(t, tx.Commit())
	checkFile(t, p)
}

func TestUniqueIndex(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, tb := clientsTable(t, p) // 3 i 4 ja comparteixen nif NULL
	must(t, tb.Update(1, "Anna Maria", "Vic", "A1"))
	must(t, tb.Delete(2))
	must(t, tb.Insert(6, "Ferran", nil, "B2")) // ha quedat lliure
	must(t, tb.Update(1, "Anna Maria", "Vic", "A9"))
	must(t, tb.Upsert(7, "Gemma", nil, "A1"))
	must(t, tx.Check(nil))
}

func TestCursorSearches(t *testing.T) {
	p, _ := newPager(t, 512)
	_, tb := clientsTable(t, p)
	// Ordre de l'índex: 4 (NULL), 5, 3, 1 (Girona, nom descendent), 2 (Reus).
	c, err := tb.Cursor("ciutat")
	must(t, err)
	girona := func() bool { return c.Matches("Girona") }
	for name, tc := range map[string]struct {
		got, want []int64
	}{
		"tot":         {ids(t, c, c.First(), c.Next, always), []int64{4, 5, 3, 1, 2}},
		"enrere":      {ids(t, c, c.Last(), c.Prev, always), []int64{2, 1, 3, 5, 4}},
		"Girona":      {ids(t, c, c.Seek("Girona"), c.Next, girona), []int64{5, 3, 1}},
		"Girona inv.": {ids(t, c, c.SeekLE("Girona"), c.Prev, girona), []int64{1, 3, 5}},
		"GT":          {ids(t, c, c.SeekGT("Girona"), c.Next, always), []int64{2}},
		"LT":          {ids(t, c, c.SeekLT("Girona"), c.Prev, always), []int64{4}},
		"NULL":        {ids(t, c, c.Seek(nil), c.Next, func() bool { return c.Matches(nil) }), []int64{4}},
		"compost":     {ids(t, c, c.Seek("Girona", "Carla"), c.Next, always), []int64{3, 1, 2}},
		"amb pk":      {ids(t, c, c.SeekGT("Girona", "Carla", 3), c.Next, always), []int64{1, 2}},
		"no hi és":    {ids(t, c, c.Seek("Lleida"), c.Next, always), []int64{2}},
		"GT de tot":   {ids(t, c, c.SeekGT(), c.Next, always), nil},
		"LE de tot":   {ids(t, c, c.SeekLE(), c.Prev, always), []int64{2, 1, 3, 5, 4}},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Errorf("%s: %v, esperava %v", name, tc.got, tc.want)
		}
	}
	c.Seek("Reus")
	if k, err := c.Key(); err != nil || !reflect.DeepEqual(k, []any{"Reus", "Bernat", int64(2)}) {
		t.Fatal(k, err)
	}
	if c.Seek(5) {
		t.Fatal("el tipus és incorrecte")
	}
	wantErr(t, c.Err(), keyenc.ErrType)
	if c.Valid() || c.Next() || c.Prev() {
		t.Fatal("després d'un error no hi ha posició")
	}
	if !c.First() || c.Err() != nil {
		t.Fatal("una cerca nova ha d'esborrar l'error")
	}
	if c.Matches(5) || !errors.Is(c.Err(), keyenc.ErrType) {
		t.Fatal(c.Err())
	}
	_, err = c.Row()
	wantErr(t, err, ErrNotFound)
	_, err = c.Key()
	wantErr(t, err, ErrNotFound)
	_, err = tb.Cursor("x")
	wantErr(t, err, ErrNoIndex)
}

func TestModifyWhileScanning(t *testing.T) {
	p, _ := newPager(t, 512)
	tx := begin(t, p)
	tb, err := tx.CreateTable(clients())
	must(t, err)
	for i := range 500 {
		must(t, tb.Insert(i, fmt.Sprint("nom", i), fmt.Sprint("ciutat", i%7), nil))
	}
	for _, name := range []string{"ciutat", ""} {
		c, err := tb.Cursor(name)
		must(t, err)
		n := 0
		for ok := c.First(); ok; ok = c.Next() {
			row, err := c.Row()
			must(t, err)
			if n++; n%2 == 0 {
				must(t, tb.Delete(row[0]))
				_, err := c.Row()
				wantErr(t, err, ErrNotFound)
			}
		}
		must(t, c.Err())
		if want := map[string]int{"ciutat": 500, "": 250}[name]; n != want {
			t.Fatalf("%q: %d visitats de %d", name, n, want)
		}
	}
	must(t, tx.Check(nil))
}

func TestSchemaEvolution(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, tb := clientsTable(t, p)
	wantErr(t, tb.AddField(Field{Name: "edat", Kind: keyenc.Int64}), ErrSchema) // sense Default
	wantErr(t, tb.AddField(Field{Name: "nom", Kind: keyenc.Int64, Nullable: true}), ErrSchema)
	wantErr(t, tb.AddField(Field{Name: "edat", Kind: keyenc.Int64, Default: "x"}), ErrSchema)
	must(t, tb.AddField(Field{Name: "edat", Kind: keyenc.Int64, Default: 18}))
	must(t, tb.AddField(Field{Name: "foto", Kind: keyenc.Bytes, Default: []byte("cap")}))
	must(t, tb.Insert(6, "Ferran", "Vic", nil, 40, []byte("jpg")))

	get := func(pk int, want ...any) {
		t.Helper()
		if row, err := tb.Get(pk); err != nil || !reflect.DeepEqual(row, want) {
			t.Fatalf("%v, %v; esperava %v", row, err, want)
		}
	}
	get(1, int64(1), "Anna", "Girona", "A1", int64(18), []byte("cap"))
	get(6, int64(6), "Ferran", "Vic", nil, int64(40), []byte("jpg"))
	row, _ := tb.Get(1)
	copy(row[5].([]byte), "XXX") // no ha d'espatllar el valor per defecte
	get(1, int64(1), "Anna", "Girona", "A1", int64(18), []byte("cap"))

	// Un índex sobre un camp nou veu els valors per defecte.
	must(t, tb.AddIndex(Index{Name: "edat", Fields: []KeyField{{Name: "edat", Desc: true}}}))
	c, err := tb.Cursor("edat")
	must(t, err)
	if got := ids(t, c, c.First(), c.Next, always); !slices.Equal(got, []int64{6, 1, 2, 3, 4, 5}) {
		t.Fatal(got)
	}
	wantErr(t, tb.DropField("edat"), ErrSchema) // és d'un índex
	wantErr(t, tb.DropField("id"), ErrSchema)
	wantErr(t, tb.DropField("res"), ErrSchema)
	must(t, tb.DropIndex("edat"))
	wantErr(t, tb.DropIndex("edat"), ErrNoIndex)
	must(t, tb.DropIndex("ciutat"))
	must(t, tb.DropField("ciutat")) // els camps de darrere canvien de posició
	get(1, int64(1), "Anna", "A1", int64(18), []byte("cap"))
	wantErr(t, tb.Insert(7, "Gemma", "A1", 1, nil), ErrBadRow)
	wantErr(t, tb.Insert(7, "Gemma", "A1", 1, []byte{}), ErrDuplicate)

	// Un camp nou amb el nom d'un d'esborrat no en recupera els valors.
	must(t, tb.AddField(Field{Name: "ciutat", Kind: keyenc.Bool, Nullable: true}))
	get(1, int64(1), "Anna", "A1", int64(18), []byte("cap"), nil)
	must(t, tb.Update(1, "Anna", "A1", 19, []byte{}, true))
	must(t, tx.Commit())
	checkFile(t, p)

	tx = beginRead(t, p)
	tb = open(t, tx, "clients")
	get(1, int64(1), "Anna", "A1", int64(19), []byte{}, true)
	get(6, int64(6), "Ferran", nil, int64(40), []byte("jpg"), nil)
}

func TestSerial(t *testing.T) {
	p, _ := newPager(t, 512)
	tx := begin(t, p)
	d := clients()
	d.Fields[0].Serial = true
	tb, err := tx.CreateTable(d)
	must(t, err)
	if got, err := tb.Def(); err != nil || !reflect.DeepEqual(got, d) {
		t.Fatalf("%+v, %v", got, err)
	}
	insert := func(want int64, row ...any) {
		t.Helper()
		if id, err := tb.InsertSerial(row...); err != nil || id != want {
			t.Fatalf("%d, %v; esperava %d", id, err, want)
		}
		if _, err := tb.Get(want); err != nil {
			t.Fatal(err)
		}
	}
	row := []any{nil, "Anna", nil, "A1"}
	insert(1, row...)
	if row[0] != nil {
		t.Fatal("no s'ha de modificar el slice del cridant")
	}
	// Una inserció fallida no gasta cap número.
	wantErr(t, tb.Insert(nil, "Z", nil, "A1"), ErrDuplicate)
	insert(2, nil, "Bernat", nil, nil)
	insert(10, int8(10), "Carla", nil, nil) // explícit: la numeració hi salta
	insert(5, 5, "David", nil, nil)
	insert(-3, -3, "Emma", nil, nil)
	insert(11, nil, "Ferran", nil, nil)
	must(t, tb.Delete(11))
	insert(12, nil, "Gemma", nil, nil) // els esborrats no es reutilitzen
	must(t, tb.Upsert(nil, "Hug", nil, nil))
	must(t, tb.Upsert(20, "Iris", nil, nil))
	wantErr(t, tb.Update(nil, "Z", nil, nil), ErrBadRow)
	_, err = tb.InsertSerial(nil, "Z")
	wantErr(t, err, ErrBadRow)
	_, err = tb.InsertSerial()
	wantErr(t, err, ErrBadRow)
	// AddIndex desa la taula; la inserció següent modifica l'arrel in-place i
	// només canvia el comptador.
	must(t, tb.AddIndex(Index{Name: "nom", Fields: []KeyField{{Name: "nom"}}}))
	must(t, tb.Delete(20))
	insert(21, nil, "Jan", nil, nil)
	must(t, tb.Delete(21))
	must(t, tx.Check(nil))
	must(t, tx.Commit())

	tx = begin(t, p)
	tb = open(t, tx, "clients")
	insert(22, nil, "Kai", nil, nil)
	must(t, tx.Rollback())
	tx = begin(t, p)
	tb = open(t, tx, "clients")
	insert(22, nil, "Laia", nil, nil) // el rollback també desfà el comptador
	insert(math.MaxInt64, int64(math.MaxInt64), "Mar", nil, nil)
	wantErr(t, tb.Insert(nil, "Z", nil, nil), ErrSerialFull)
	_, err = tb.InsertSerial(nil, "Z", nil, nil)
	wantErr(t, err, ErrSerialFull)
	tb.serial = 3
	wantErr(t, tx.Check(nil), ErrCorrupt)
	must(t, tx.Rollback())
	checkFile(t, p)
}

func TestAdvanceSerial(t *testing.T) {
	p, _ := newPager(t, 512)
	tx := begin(t, p)
	def := Def{Name: "s", Fields: []Field{{Name: "id", Kind: keyenc.Int64, Serial: true}}, Key: []KeyField{{Name: "id"}}}
	tb, err := tx.CreateTable(def)
	must(t, err)
	must(t, tb.AdvanceSerial(10))
	must(t, tb.AdvanceSerial(4)) // no torna enrere
	must(t, tx.Commit())         // sense cap registre també s'ha de desar
	r := beginRead(t, p)
	tb = open(t, r, "s")
	if tb.LastSerial() != 10 {
		t.Fatal(tb.LastSerial())
	}
	wantErr(t, tb.AdvanceSerial(20), ErrReadOnly)
	must(t, r.Rollback())
	tx = begin(t, p)
	n, err := open(t, tx, "s").InsertSerial(nil)
	must(t, err)
	if n != 11 {
		t.Fatal(n)
	}
	def.Name, def.Fields[0].Serial = "x", false
	tb, err = tx.CreateTable(def)
	must(t, err)
	wantErr(t, tb.AdvanceSerial(1), ErrNoSerial)
	must(t, tx.Commit())
}

func TestSerialDefs(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, tb := clientsTable(t, p)
	_, err := tb.InsertSerial(nil, "Z", nil, nil)
	wantErr(t, err, ErrNoSerial)
	wantErr(t, tb.AddField(Field{Name: "n", Kind: keyenc.Int64, Serial: true}), ErrSchema)
	for name, f := range map[string]Field{
		"tipus":    {Name: "n", Kind: keyenc.Uint64, Serial: true},
		"nullable": {Name: "n", Kind: keyenc.Int64, Serial: true, Nullable: true},
		"default":  {Name: "n", Kind: keyenc.Int64, Serial: true, Default: 1},
		"dos":      {Name: "n", Kind: keyenc.Int64, Serial: true},
	} {
		d := clients()
		d.Name = "altra"
		d.Fields[0].Serial = name == "dos"
		d.Fields = append(d.Fields, f)
		if _, err := tx.CreateTable(d); !errors.Is(err, ErrSchema) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// També pot ser fora de la clau, i llavors es pot esborrar.
	d := clients()
	d.Name = "altra"
	d.Fields = append(d.Fields, Field{Name: "n", Kind: keyenc.Int64, Serial: true})
	tb, err = tx.CreateTable(d)
	must(t, err)
	if n, err := tb.InsertSerial(7, "Anna", nil, nil, nil); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	must(t, tb.DropField("n"))
	must(t, tb.Insert(8, "Bernat", nil, nil))
	must(t, tx.Commit())
	checkFile(t, p)
}

func TestSchemaVersionLimit(t *testing.T) {
	p, _ := newPager(t, 512)
	_, tb := clientsTable(t, p)
	tb.meta.Version = 1<<16 - 1
	wantErr(t, tb.AddField(Field{Name: "x", Kind: keyenc.Bool, Nullable: true}), ErrSchema)
	wantErr(t, tb.DropField("ciutat"), ErrSchema)
}

func TestAddIndexFailureIsUndone(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, tb := clientsTable(t, p)
	for i := 100; i < 400; i++ {
		must(t, tb.Insert(i, fmt.Sprint("nom", i), "Vic", nil))
	}
	wantErr(t, tb.AddIndex(Index{Name: "u", Fields: []KeyField{{Name: "ciutat"}}, Unique: true}), ErrDuplicate)
	must(t, tb.Insert(400, strings.Repeat("x", 108), "Vic", nil)) // cap a "ciutat" però no a "u"
	wantErr(t, tb.AddIndex(Index{Name: "u", Fields: []KeyField{{Name: "nom"}, {Name: "ciutat"}, {Name: "id"}}}), btree.ErrKeyTooLarge)
	wantErr(t, tb.AddIndex(Index{Name: "nif", Fields: []KeyField{{Name: "nom"}}}), ErrIndexExists)
	wantErr(t, tb.AddIndex(Index{Name: "u", Fields: []KeyField{{Name: "res"}}}), ErrSchema)
	wantErr(t, tb.AddIndex(Index{Name: "u"}), ErrSchema)
	_, err := tb.Cursor("u")
	wantErr(t, err, ErrNoIndex)
	must(t, tb.Insert(401, "Z", "Vic", nil))
	must(t, tb.AddIndex(Index{Name: "u", Fields: []KeyField{{Name: "nom"}}, Unique: true}))
	must(t, tx.Commit())
	checkFile(t, p)
}

func TestInvalidDefs(t *testing.T) {
	p, _ := newPager(t, 512)
	tx := begin(t, p)
	for name, change := range map[string]func(d *Def){
		"sense nom":       func(d *Def) { d.Name = "" },
		"nom llarg":       func(d *Def) { d.Name = strings.Repeat("x", MaxName+1) },
		"nom no UTF-8":    func(d *Def) { d.Name = "\xff" },
		"camp sense nom":  func(d *Def) { d.Fields[1].Name = "" },
		"camp repetit":    func(d *Def) { d.Fields[1].Name = "id" },
		"tipus":           func(d *Def) { d.Fields[1].Kind = 99 },
		"tipus i default": func(d *Def) { d.Fields[1].Kind = 99; d.Fields[1].Default = 1 },
		"sense clau":      func(d *Def) { d.Key = nil },
		"clau nul·la":     func(d *Def) { d.Key = []KeyField{{Name: "nif"}} },
		"clau repetida":   func(d *Def) { d.Key = []KeyField{{Name: "id"}, {Name: "id"}} },
		"clau inexistent": func(d *Def) { d.Key = []KeyField{{Name: "res"}} },
		"clau Text": func(d *Def) {
			d.Fields[0].Kind = keyenc.String
			d.Key[0].Text = true
		},
		"Text d'un número": func(d *Def) { d.Indexes[1].Fields = []KeyField{{Name: "id", Text: true}} },
		"ref amb Text": func(d *Def) { // "ciutat" només té un índex Text
			d.Fields[2].Ref = "clients"
			d.Fields[0].Kind = keyenc.String
			d.Indexes[0].Fields[0].Text = true
		},
		"índex repetit":   func(d *Def) { d.Indexes[1].Name = "ciutat" },
		"índex sense nom": func(d *Def) { d.Indexes[1].Name = "" },
		"índex inexist.":  func(d *Def) { d.Indexes[1].Fields[0].Name = "res" },
	} {
		d := clients()
		change(&d)
		if _, err := tx.CreateTable(d); !errors.Is(err, ErrSchema) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if names, err := tx.Tables(); err != nil || len(names) != 0 {
		t.Fatal(names, err)
	}
}

func TestTables(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, tb := clientsTable(t, p)
	_, err := tx.CreateTable(clients())
	wantErr(t, err, ErrTableExists)
	must(t, tb.DropIndex("ciutat"))
	must(t, tb.Insert(50, strings.Repeat("llarg", 1000), nil, nil)) // amb overflow
	other := clients()
	other.Name = "altres"
	_, err = tx.CreateTable(other)
	must(t, err)
	must(t, tx.Commit())
	checkFile(t, p)

	tx = begin(t, p)
	tb = open(t, tx, "clients")
	c, err := tb.Cursor("")
	must(t, err)
	must(t, tx.DropTable("clients"))
	wantErr(t, tx.DropTable("clients"), ErrNoTable)
	_, err = tx.Table("clients")
	wantErr(t, err, ErrNoTable)
	wantErr(t, tb.Insert(9, "Z", nil, nil), ErrNoTable)
	_, err = tb.Get(1)
	wantErr(t, err, ErrNoTable)
	if c.First() {
		t.Fatal("la taula ja no hi és")
	}
	wantErr(t, c.Err(), ErrNoTable)
	must(t, tx.Commit())
	checkFile(t, p)
	tx = beginRead(t, p)
	if names, _ := tx.Tables(); !slices.Equal(names, []string{"altres"}) {
		t.Fatal(names)
	}
}

func TestReadOnly(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, _ := clientsTable(t, p)
	must(t, tx.Commit())
	tx = beginRead(t, p)
	tb := open(t, tx, "clients")
	_, err := tx.CreateTable(clients())
	for _, err := range []error{
		err, tx.DropTable("clients"), tx.Commit(), tb.Insert(9, "Z", nil, nil), tb.Delete(1),
		tb.AddIndex(Index{}), tb.DropIndex("nif"), tb.AddField(Field{}), tb.DropField("nif"),
	} {
		wantErr(t, err, ErrReadOnly)
	}
}

// Si un índex no quadra amb les dades, s'ha de detectar i no es pot confirmar.
func TestInconsistentIndex(t *testing.T) {
	p, _ := newPager(t, 512)
	for name, breakIt := range map[string]func(tb *Table, entry []byte){
		"falta": func(tb *Table, entry []byte) { tb.indexes[1].tree.Delete(entry) },
		"sobra": func(tb *Table, entry []byte) { tb.indexes[1].tree.Put(append(entry, 0), nil) },
		"una altra": func(tb *Table, entry []byte) {
			tb.indexes[1].tree.Delete(entry)
			tb.indexes[1].tree.Put(append(entry, 0), nil)
		},
		"clau": func(tb *Table, _ []byte) {
			tb.DropIndex("ciutat") // si no, ho detectaria l'índex
			tb.DropIndex("nif")
			rec, _ := tb.layout.Append(nil, []any{8, "Anna", "Girona", "A1"})
			pk, _ := tb.pk.spec.Encode(nil, 1)
			tb.primary.Put(pk, rec)
		},
		"versió": func(tb *Table, _ []byte) {
			pk, _ := tb.pk.spec.Encode(nil, 1)
			tb.primary.Put(pk, []byte{77, 0, 0, 0})
		},
	} {
		tx, tb := clientsTable(t, p)
		row, _ := tb.Get(1)
		pk, _ := tb.pk.encode(row)
		entry, _, _ := tb.entry(tb.indexes[1], row, pk)
		breakIt(tb, entry)
		if err := tx.Check(nil); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v", name, err)
		}
		if name == "falta" {
			wantErr(t, tb.Delete(1), ErrCorrupt)
			wantErr(t, tb.Insert(9, "Z", nil, nil), ErrTxBroken)
			_, err := tx.Table("clients")
			wantErr(t, err, ErrTxBroken)
			wantErr(t, tx.Commit(), ErrTxBroken)
			checkFile(t, p) // no s'ha desat res
		}
		tx.Rollback()
	}
	tx, tb := clientsTable(t, p)
	pk, _ := tb.pk.spec.Encode(nil, 1)
	tb.primary.Delete(pk)
	c, _ := tb.Cursor("nif")
	c.Seek("A1")
	_, err := c.Row()
	wantErr(t, err, ErrCorrupt)
	tx.Rollback()
}

func TestCorruptCatalog(t *testing.T) {
	p, _ := newPager(t, 512)
	good, err := newMeta(clients())
	must(t, err)
	for name, change := range map[string]func(m *tableMeta){
		"nom":      func(m *tableMeta) { m.Name = "x" },
		"versió":   func(m *tableMeta) { m.Version = 0 },
		"afegit":   func(m *tableMeta) { m.Fields[1].Added = 5 },
		"esborrat": func(m *tableMeta) { m.Fields[1].Dropped = 1 },
		"default":  func(m *tableMeta) { m.Fields[1].Default = []byte{1} },
		"part":     func(m *tableMeta) { m.Key = []partMeta{{Field: 50}} },
		"serial":   func(m *tableMeta) { m.Serial = -1 },
		"negatiu":  func(m *tableMeta) { m.Key = []partMeta{{Field: -1}} },
	} {
		tx := begin(t, p)
		m := good.clone()
		change(&m)
		b, _ := m.marshal()
		must(t, tx.cat.Put([]byte("clients"), b))
		if _, err := tx.Table("clients"); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v", name, err)
		}
		tx.Rollback()
	}
	tx := begin(t, p)
	must(t, tx.cat.Put([]byte("clients"), []byte("{")))
	_, err = tx.Table("clients")
	wantErr(t, err, ErrCorrupt)
}

// ---------------------------------------------------------------- model

// model és una taula en memòria. L'ordre el decideix compareValues, que no fa
// servir keyenc.
type model struct {
	fields  []Field
	key     []KeyField
	indexes []Index
	rows    [][]any
}

func (m model) clone() model {
	m.fields, m.indexes = slices.Clone(m.fields), slices.Clone(m.indexes)
	m.rows = slices.Clone(m.rows)
	for i := range m.rows {
		m.rows[i] = slices.Clone(m.rows[i])
	}
	return m
}

func (m *model) pos(name string) int {
	return slices.IndexFunc(m.fields, func(f Field) bool { return f.Name == name })
}

func compareValues(a, b any) int {
	if a == nil || b == nil {
		switch {
		case a == nil && b == nil:
			return 0
		case a == nil:
			return -1
		}
		return 1
	}
	switch x := a.(type) {
	case int64:
		return cmp.Compare(x, b.(int64))
	case uint64:
		return cmp.Compare(x, b.(uint64))
	case float64:
		return cmp.Compare(x, b.(float64))
	case string:
		return cmp.Compare(x, b.(string))
	case []byte:
		return bytes.Compare(x, b.([]byte))
	case bool:
		if x == b.(bool) {
			return 0
		} else if x {
			return 1
		}
		return -1
	}
	panic("tipus inesperat")
}

func (m *model) compare(key []KeyField, a, b []any) int {
	for _, k := range key {
		p := m.pos(k.Name)
		x, y := a[p], b[p]
		if k.Text && x != nil && y != nil {
			x, y = keyenc.Fold(x.(string)), keyenc.Fold(y.(string))
		}
		c := compareValues(x, y)
		if k.Desc {
			c = -c
		}
		if c != 0 {
			return c
		}
	}
	return 0
}

func (m *model) find(row []any) int {
	return slices.IndexFunc(m.rows, func(r []any) bool { return m.compare(m.key, r, row) == 0 })
}

func (m *model) conflicts(ix Index, row []any) bool {
	for _, k := range ix.Fields {
		if row[m.pos(k.Name)] == nil {
			return false
		}
	}
	return slices.ContainsFunc(m.rows, func(r []any) bool {
		return m.compare(ix.Fields, r, row) == 0 && m.compare(m.key, r, row) != 0
	})
}

// verify compara cada ordre de la taula amb el del model, en tots dos sentits.
func (m *model) verify(t testing.TB, tb *Table) {
	t.Helper()
	for _, ix := range append([]Index{{}}, m.indexes...) {
		want := slices.Clone(m.rows)
		key := append(slices.Clone(ix.Fields), m.key...)
		slices.SortFunc(want, func(a, b []any) int { return m.compare(key, a, b) })
		c, err := tb.Cursor(ix.Name)
		must(t, err)
		i := 0
		for ok := c.First(); ok; ok = c.Next() {
			row, err := c.Row()
			must(t, err)
			if i >= len(want) || !reflect.DeepEqual(row, want[i]) {
				t.Fatalf("índex %q, posició %d: %v", ix.Name, i, row)
			}
			i++
		}
		must(t, c.Err())
		if i != len(want) {
			t.Fatalf("índex %q: %d registres de %d", ix.Name, i, len(want))
		}
		for ok := c.Last(); ok; ok = c.Prev() {
			i--
			k, err := c.Key()
			must(t, err)
			for j, f := range key[:len(k)] {
				v := want[i][m.pos(f.Name)]
				if s, ok := v.(string); ok && f.Text {
					v = keyenc.Fold(s)
				}
				if compareValues(k[j], v) != 0 {
					t.Fatalf("índex %q enrere, posició %d: %v", ix.Name, i, k)
				}
			}
		}
		must(t, c.Err())
		if i != 0 {
			t.Fatalf("índex %q enrere: en falten %d", ix.Name, i)
		}
	}
}

func randValue(rng *rand.Rand, f Field) any {
	if f.Nullable && rng.Intn(4) == 0 {
		return nil
	}
	s := []string{"", "a", "a\x00", "ab", "b", "é", "zz\xff", "A", "È", "B"}[rng.Intn(10)]
	switch f.Kind {
	case keyenc.Int64:
		return int64(rng.Intn(60) - 30)
	case keyenc.Uint64:
		return uint64(rng.Intn(60))
	case keyenc.Float64:
		return float64(rng.Intn(60)-30) / 4
	case keyenc.String:
		return s
	case keyenc.Bytes:
		return []byte(s)
	}
	return rng.Intn(2) == 0
}

func TestModel(t *testing.T) {
	defer func(n int) { fillBatch = n }(fillBatch)
	fillBatch = 500
	for seed := int64(1); seed <= 12; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { runModel(t, seed) })
	}
}

func runModel(t *testing.T, seed int64) {
	defer func(n int) { copyBatch = n }(copyBatch)
	copyBatch = 3000 // perquè Copy faci diversos commits
	rng := rand.New(rand.NewSource(seed))
	p, path := newPager(t, 512)
	committed := model{
		fields: []Field{
			{Name: "a", Kind: keyenc.String}, {Name: "b", Kind: keyenc.Int64},
			{Name: "gros", Kind: keyenc.Bytes}, {Name: "c", Kind: keyenc.Int64, Nullable: true},
		},
		key:     []KeyField{{Name: "a", Desc: true}, {Name: "b"}},
		indexes: []Index{{Name: "i0", Fields: []KeyField{{Name: "c", Desc: true}}}},
	}
	tx := begin(t, p)
	_, err := tx.CreateTable(Def{"t", committed.fields, committed.key, committed.indexes})
	must(t, err)
	must(t, tx.Commit())
	serial := 0

	reopen := func() {
		must(t, p.Close())
		p, err = pager.Open(path, &pager.Options{NoSync: true, CachePages: 16, TxPages: 5})
		must(t, err)
		q := p
		t.Cleanup(func() { q.Close() })
	}
	for range 40 {
		m := committed.clone()
		b, err := os.ReadFile(path)
		must(t, err)
		metas := b[:2*512]
		snap := beginRead(t, p)

		tx := begin(t, p)
		tb := open(t, tx, "t")
		for range rng.Intn(60) {
			row := make([]any, len(m.fields))
			for i, f := range m.fields {
				row[i] = randValue(rng, f)
			}
			if rng.Intn(10) == 0 {
				row[2] = make([]byte, rng.Intn(2000))
			}
			at := m.find(row)
			switch n := rng.Intn(100); {
			case n < 70:
				dup := slices.ContainsFunc(m.indexes, func(ix Index) bool { return ix.Unique && m.conflicts(ix, row) })
				mode := writeMode(rng.Intn(3))
				var want error
				switch {
				case mode == modeInsert && at >= 0:
					want = ErrDuplicate
				case mode == modeUpdate && at < 0:
					want = ErrNotFound
				case dup:
					want = ErrDuplicate
				}
				if err := tb.write(row, mode); !errors.Is(err, want) {
					t.Fatalf("write(%v, %d) = %v, esperava %v", row, mode, err, want)
				}
				if want == nil && at >= 0 {
					m.rows[at] = row
				} else if want == nil {
					m.rows = append(m.rows, row)
				}
			case n < 88:
				// Per esborrar es tria sovint un registre que hi és.
				if at < 0 && len(m.rows) > 0 && rng.Intn(3) > 0 {
					at = rng.Intn(len(m.rows))
					row = m.rows[at]
				}
				err := tb.Delete(row[0], row[1])
				if at < 0 {
					wantErr(t, err, ErrNotFound)
					continue
				}
				must(t, err)
				m.rows = slices.Delete(m.rows, at, at+1)
			case n < 91:
				serial++
				f := Field{Name: fmt.Sprint("f", serial), Kind: keyenc.Kind(1 + rng.Intn(6)), Nullable: rng.Intn(2) == 0}
				if def := randValue(rng, f); def != nil {
					f.Default = def
				}
				must(t, tb.AddField(f))
				m.fields = append(m.fields, f)
				for i := range m.rows {
					m.rows[i] = append(m.rows[i], f.Default)
				}
			case n < 94:
				i := 3 + rng.Intn(len(m.fields)) // pot sortir del rang: cap camp
				if i >= len(m.fields) {
					continue
				}
				name := m.fields[i].Name
				used := slices.ContainsFunc(m.indexes, func(ix Index) bool {
					return slices.ContainsFunc(ix.Fields, func(k KeyField) bool { return k.Name == name })
				})
				err := tb.DropField(name)
				if used {
					wantErr(t, err, ErrSchema)
					continue
				}
				must(t, err)
				m.fields = slices.Delete(m.fields, i, i+1)
				for j := range m.rows {
					m.rows[j] = slices.Delete(m.rows[j], i, i+1)
				}
			case n < 98 && len(m.indexes) < 4:
				serial++
				ix := Index{Name: fmt.Sprint("i", serial), Unique: rng.Intn(2) == 0}
				for _, i := range rng.Perm(len(m.fields))[:1+rng.Intn(2)] {
					if i != 2 { // "gros" no cap en una clau
						ix.Fields = append(ix.Fields, KeyField{m.fields[i].Name, rng.Intn(2) == 0, m.fields[i].Kind == keyenc.String && rng.Intn(2) == 0})
					}
				}
				if len(ix.Fields) == 0 {
					continue
				}
				dup := ix.Unique && slices.ContainsFunc(m.rows, func(r []any) bool { return m.conflicts(ix, r) })
				err := tb.AddIndex(ix)
				if dup {
					wantErr(t, err, ErrDuplicate)
					continue
				}
				must(t, err)
				m.indexes = append(m.indexes, ix)
			case len(m.indexes) > 0:
				i := rng.Intn(len(m.indexes))
				must(t, tb.DropIndex(m.indexes[i].Name))
				m.indexes = slices.Delete(m.indexes, i, i+1)
			}
		}
		m.verify(t, tb)
		must(t, tx.Check(nil))
		rolledBack := rng.Intn(5) == 0
		if rolledBack {
			must(t, tx.Rollback())
		} else {
			must(t, tx.Commit())
		}
		// El snapshot d'abans de la transacció no ha de veure res de nou.
		committed.verify(t, open(t, snap, "t"))
		must(t, snap.Rollback())
		switch {
		case rolledBack:
		case rng.Intn(5) == 0: // caiguda abans d'escriure la meta-pàgina
			must(t, p.Close())
			f, err := os.OpenFile(path, os.O_RDWR, 0)
			must(t, err)
			_, err = f.WriteAt(metas, 0)
			must(t, err)
			must(t, f.Close())
			reopen()
		default:
			committed = m
		}
		if rng.Intn(6) == 0 {
			reopen()
		}
		checkFile(t, p)
		r := beginRead(t, p)
		committed.verify(t, open(t, r, "t"))
		if rng.Intn(5) == 0 { // es continua treballant amb una còpia compacta
			q, qpath := newPager(t, 512)
			must(t, Copy(r, q))
			must(t, r.Rollback())
			must(t, p.Close())
			p, path = q, qpath
			checkFile(t, p)
			r = beginRead(t, p)
			committed.verify(t, open(t, r, "t"))
		}
		must(t, r.Rollback())
	}
}

func BenchmarkInsert(b *testing.B) {
	p, _ := newPager(b, 4096)
	tx := begin(b, p)
	tb, err := tx.CreateTable(clients())
	must(b, err)
	b.ResetTimer()
	for i := range b.N {
		must(b, tb.Insert(i, "un nom qualsevol", "Igualada", nil))
	}
}

func BenchmarkGet(b *testing.B) {
	p, _ := newPager(b, 4096)
	_, tb := clientsTable(b, p)
	b.ResetTimer()
	for range b.N {
		if _, err := tb.Get(3); err != nil {
			b.Fatal(err)
		}
	}
}

// Un índex nou s'omple a trossos: els duplicats es troben igual, siguin al mateix
// tros o no, i els NULL no hi compten.
func TestAddIndexInBatches(t *testing.T) {
	defer func(n int) { fillBatch = n }(fillBatch)
	for _, batch := range []int{1, 300, 5000, 1 << 20} {
		fillBatch = batch
		p, _ := newPager(t, 512)
		w := begin(t, p)
		tb, err := w.CreateTable(Def{Name: "t", Key: []KeyField{{Name: "id"}}, Fields: []Field{
			{Name: "id", Kind: keyenc.Int64}, {Name: "v", Kind: keyenc.Int64, Nullable: true}}})
		must(t, err)
		for _, i := range rand.New(rand.NewSource(1)).Perm(500) {
			var v any
			if i%5 != 0 {
				v = i * 7919 % 1000
			}
			must(t, tb.Insert(i, v))
		}
		must(t, tb.Insert(1000, 7919%1000))
		err = tb.AddIndex(Index{Name: "v", Fields: []KeyField{{Name: "v"}}, Unique: true})
		wantErr(t, err, ErrDuplicate)
		var c *ConflictError
		if !errors.As(err, &c) || c.Index != "v" || c.Values[0] != int64(919) {
			t.Fatalf("tros de %d: %v", batch, err)
		}
		must(t, w.Check(nil))
		must(t, tb.Delete(1000))
		must(t, tb.AddIndex(Index{Name: "v", Fields: []KeyField{{Name: "v"}}, Unique: true}))
		must(t, w.Check(nil))
		must(t, w.Commit())
	}
}
