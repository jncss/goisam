package table

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"github.com/jncss/goisam/keyenc"
)

// invoices fa referència a clients de dues maneres: amb un índex, i amb la clau.
func invoices() Def {
	return Def{
		Name: "factures",
		Fields: []Field{
			{Name: "id", Kind: keyenc.Int64},
			{Name: "client", Kind: keyenc.Int64, Ref: "clients"},
			{Name: "pagador", Kind: keyenc.Int64, Nullable: true, Ref: "clients"},
			{Name: "anterior", Kind: keyenc.Int64, Nullable: true, Ref: "factures"},
		},
		Key: []KeyField{{Name: "client", Desc: true}, {Name: "id"}},
		Indexes: []Index{
			{Name: "pagador", Fields: []KeyField{{Name: "pagador", Desc: true}, {Name: "id"}}},
		},
	}
}

func TestRefDefs(t *testing.T) {
	p, _ := newPager(t, 4096)
	tx, _ := clientsTable(t, p)
	_, err := tx.CreateTable(invoices())
	wantErr(t, err, ErrSchema) // "anterior" no té cap índex

	ok := func() Def { // sense anterior, que vol una clau d'un sol camp
		d := invoices()
		d.Fields = d.Fields[:3]
		return d
	}
	for name, change := range map[string]func(*Def){
		"sense taula":    func(d *Def) { d.Fields[1].Ref = "no hi és" },
		"tipus diferent": func(d *Def) { d.Fields[1].Kind = keyenc.Uint64 },
		"clau composta":  func(d *Def) { d.Fields[1].Ref = "factures" },
		"nom dolent":     func(d *Def) { d.Fields[1].Ref = "a\x00" },
		"índex al mig":   func(d *Def) { f := d.Indexes[0].Fields; f[0], f[1] = f[1], f[0] },
	} {
		d := ok()
		change(&d)
		if _, err := tx.CreateTable(d); err == nil {
			t.Error(name)
		} else {
			wantErr(t, err, ErrSchema)
		}
	}
	f, err := tx.CreateTable(ok())
	must(t, err)
	if d, _ := f.Def(); d.Fields[1].Ref != "clients" || d.Fields[0].Ref != "" {
		t.Fatal(d)
	}
	wantErr(t, f.DropIndex("pagador"), ErrSchema)
	must(t, f.Insert(1, 1, nil)) // i la taula continua bé
	wantErr(t, tx.DropTable("clients"), ErrInUse)
	wantErr(t, f.AddRef("client", "clients"), ErrSchema) // ja en té
	wantErr(t, f.AddRef("id", "clients"), ErrSchema)     // sense índex
	wantErr(t, f.AddRef("no", "clients"), ErrSchema)
	wantErr(t, f.DropRef("id"), ErrSchema)
	must(t, f.DropRef("pagador"))
	wantErr(t, f.AddRef("pagador", ""), ErrSchema)
	wantErr(t, f.AddRef("pagador", "x"), ErrSchema)
	must(t, f.DropIndex("pagador"))
	wantErr(t, tx.DropTable("clients"), ErrInUse)
	must(t, f.DropRef("client"))
	must(t, tx.DropTable("clients"))
}

func TestAddRefChecksRows(t *testing.T) {
	p, _ := newPager(t, 4096)
	tx, _ := clientsTable(t, p)
	d := invoices()
	d.Fields = d.Fields[:3]
	d.Fields[2].Ref = ""
	f, err := tx.CreateTable(d)
	must(t, err)
	must(t, f.Insert(1, 1, 99))
	wantErr(t, f.AddRef("pagador", "clients"), ErrNoRef)
	must(t, f.Insert(2, 1, 98)) // no ha quedat posada
	must(t, f.Update(1, 1, nil))
	must(t, f.Update(2, 1, 1))
	must(t, f.AddRef("pagador", "clients"))
	wantErr(t, f.Insert(3, 1, 98), ErrNoRef)
	must(t, tx.Commit())
	r := beginRead(t, p)
	wantErr(t, open(t, r, "factures").AddRef("x", "y"), ErrReadOnly)
	wantErr(t, open(t, r, "factures").DropRef("client"), ErrReadOnly)
}

// Check ha de veure una referència trencada, que amb l'API no es pot fer.
func TestCheckRefs(t *testing.T) {
	for _, whole := range []bool{false, true} {
		p, _ := newPager(t, 4096)
		tx, c := clientsTable(t, p)
		d := invoices()
		d.Fields = d.Fields[:3]
		f, err := tx.CreateTable(d)
		must(t, err)
		must(t, f.Insert(1, 1, nil))
		must(t, tx.Check(nil))
		if whole {
			_, err = tx.cat.Delete([]byte("clients"))
			delete(tx.tables, "clients")
		} else {
			tx.refs = map[string][]string{} // com si ningú no hi fes referència
			err = c.Delete(1)
		}
		must(t, err)
		wantErr(t, tx.Check(nil), ErrCorrupt)
	}
}

// TestRefModel compara dues taules que es fan referència, l'una també a si
// mateixa, amb un model.
func TestRefModel(t *testing.T) {
	for seed := int64(1); seed <= 30; seed++ {
		rng := rand.New(rand.NewSource(seed))
		p, _ := newPager(t, 512)
		type node struct{ pare, altre any } // claus int64, o nil
		nodes, altres := map[int64]node{}, map[int64]any{}
		tx := begin(t, p)
		desc := rng.Intn(2) == 0
		n, err := tx.CreateTable(Def{
			Name: "nodes",
			Fields: []Field{{Name: "id", Kind: keyenc.Int64}, {Name: "pare", Kind: keyenc.Int64, Nullable: true},
				{Name: "altre", Kind: keyenc.Int64, Nullable: true}},
			Key: []KeyField{{Name: "id", Desc: desc}},
			Indexes: []Index{{Name: "p", Fields: []KeyField{{Name: "pare", Desc: !desc}, {Name: "altre"}}},
				{Name: "a", Fields: []KeyField{{Name: "altre"}}}},
		})
		must(t, err)
		// La clau primària d'altres també és una referència a nodes.
		a, err := tx.CreateTable(Def{
			Name:    "altres",
			Fields:  []Field{{Name: "id", Kind: keyenc.Int64, Ref: "nodes"}, {Name: "n", Kind: keyenc.Int64, Nullable: true, Ref: "nodes"}},
			Key:     []KeyField{{Name: "id"}},
			Indexes: []Index{{Name: "n", Fields: []KeyField{{Name: "n"}}, Unique: true}},
		})
		must(t, err)
		must(t, n.AddRef("pare", "nodes"))
		must(t, n.AddRef("altre", "altres"))

		id := func() int64 { return int64(rng.Intn(12)) }
		opt := func() any {
			if rng.Intn(3) == 0 {
				return nil
			}
			return id()
		}
		for step := range 1500 {
			k := id()
			switch rng.Intn(4) {
			case 0, 1:
				row := node{opt(), opt()}
				_, exists := nodes[k]
				want := error(nil)
				if v, ok := row.pare.(int64); ok && v != k {
					if _, ok := nodes[v]; !ok {
						want = ErrNoRef
					}
				}
				if v, ok := row.altre.(int64); ok {
					if _, ok := altres[v]; !ok {
						want = ErrNoRef
					}
				}
				if _, err := n.Get(k); (err == nil) != exists {
					t.Fatal(err)
				}
				if err := n.Upsert(k, row.pare, row.altre); want != nil {
					wantErr(t, err, want)
				} else {
					must(t, err)
					nodes[k] = row
				}
			case 2:
				v := opt()
				var want error
				for k2, v2 := range altres {
					if v != nil && v2 == v && k2 != k {
						want = ErrDuplicate
					}
				}
				if want == nil {
					_, ok := nodes[k]
					if v != nil {
						_, ok2 := nodes[v.(int64)]
						ok = ok && ok2
					}
					if !ok {
						want = ErrNoRef
					}
				}
				if err := a.Upsert(k, v); want != nil {
					wantErr(t, err, want)
				} else {
					must(t, err)
					altres[k] = v
				}
			case 3:
				if rng.Intn(2) == 0 {
					var want error
					if _, ok := altres[k]; !ok {
						want = ErrNotFound
					}
					for _, x := range nodes {
						if want == nil && x.altre == any(k) {
							want = ErrInUse
						}
					}
					if err := a.Delete(k); want != nil {
						wantErr(t, err, want)
					} else {
						must(t, err)
						delete(altres, k)
					}
					continue
				}
				var want error
				if _, ok := nodes[k]; !ok {
					want = ErrNotFound
				}
				for k2, x := range nodes {
					if want == nil && x.pare == any(k) && k2 != k {
						want = ErrInUse
					}
				}
				for k2, v := range altres {
					if want == nil && (k2 == k || v == any(k)) {
						want = ErrInUse
					}
				}
				if err := n.Delete(k); want != nil {
					wantErr(t, err, want)
				} else {
					must(t, err)
					delete(nodes, k)
				}
			}
			if step%100 == 0 {
				must(t, tx.Check(nil))
				must(t, tx.Commit())
				tx = begin(t, p)
				n, a = open(t, tx, "nodes"), open(t, tx, "altres")
			}
		}
		var got []string
		c, err := n.Cursor("")
		must(t, err)
		for ok := c.First(); ok; ok = c.Next() {
			row, err := c.Row()
			must(t, err)
			got = append(got, fmt.Sprint(row))
		}
		var want []string
		for k, x := range nodes {
			want = append(want, fmt.Sprint([]any{k, x.pare, x.altre}))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatal(got, want)
		}
		must(t, tx.Commit())
		checkFile(t, p)
	}
}

func BenchmarkDeleteManyTables(b *testing.B) {
	p, _ := newPager(b, 4096)
	tx := begin(b, p)
	_, err := tx.CreateTable(clients())
	must(b, err)
	for i := range 20 {
		d := invoices()
		d.Fields = d.Fields[:3]
		d.Name = fmt.Sprint("t", i)
		_, err := tx.CreateTable(d)
		must(b, err)
	}
	b.ResetTimer()
	for range b.N {
		tx.refs = nil
		clear(tx.tables)
		_, err := tx.referers("clients")
		must(b, err)
	}
}

// Dins d'una transacció, crear i esborrar taules canvia qui fa referència a qui.
func TestRefsChangeInsideTx(t *testing.T) {
	p, _ := newPager(t, 4096)
	tx, c := clientsTable(t, p)
	must(t, c.Delete(5)) // ja s'ha mirat qui hi fa referència: ningú
	d := invoices()
	d.Fields = d.Fields[:3]
	f, err := tx.CreateTable(d)
	must(t, err)
	must(t, f.Insert(1, 1, 2))
	wantErr(t, c.Delete(1), ErrInUse)
	wantErr(t, c.Delete(2), ErrInUse)
	must(t, tx.DropTable("factures"))
	must(t, c.Delete(1))

	self := Def{Name: "arbre",
		Fields:  []Field{{Name: "id", Kind: keyenc.Int64}, {Name: "pare", Kind: keyenc.Int64, Nullable: true, Ref: "arbre"}},
		Key:     []KeyField{{Name: "id"}},
		Indexes: []Index{{Name: "pare", Fields: []KeyField{{Name: "pare"}}}},
	}
	a, err := tx.CreateTable(self)
	must(t, err)
	must(t, a.Insert(1, nil))
	must(t, a.Insert(2, 1))
	must(t, tx.DropTable("arbre")) // només s'hi refereix ella mateixa
	must(t, tx.Commit())
	checkFile(t, p)
}
