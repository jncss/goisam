package table

import (
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"github.com/jncss/goisam/internal/keyenc"
)

// invoices refers to clients in two ways: with an index, and with the key.
func invoices() Def {
	return Def{
		Name: "invoices",
		Fields: []Field{
			{Name: "id", Kind: keyenc.Int64},
			{Name: "client", Kind: keyenc.Int64, Ref: "clients"},
			{Name: "payer", Kind: keyenc.Int64, Nullable: true, Ref: "clients"},
			{Name: "previous", Kind: keyenc.Int64, Nullable: true, Ref: "invoices"},
		},
		Key: []KeyField{{Name: "client", Desc: true}, {Name: "id"}},
		Indexes: []Index{
			{Name: "payer", Fields: []KeyField{{Name: "payer", Desc: true}, {Name: "id"}}},
		},
	}
}

func TestRefDefs(t *testing.T) {
	p, _ := newPager(t, 4096)
	tx, _ := clientsTable(t, p)
	_, err := tx.CreateTable(invoices())
	wantErr(t, err, ErrSchema) // "previous" has no index

	ok := func() Def { // without previous, which needs a key of a single field
		d := invoices()
		d.Fields = d.Fields[:3]
		return d
	}
	for name, change := range map[string]func(*Def){
		"no table":            func(d *Def) { d.Fields[1].Ref = "not there" },
		"different type":      func(d *Def) { d.Fields[1].Kind = keyenc.Uint64 },
		"composite key":       func(d *Def) { d.Fields[1].Ref = "invoices" },
		"bad name":            func(d *Def) { d.Fields[1].Ref = "a\x00" },
		"index in the middle": func(d *Def) { f := d.Indexes[0].Fields; f[0], f[1] = f[1], f[0] },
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
	wantErr(t, f.DropIndex("payer"), ErrSchema)
	must(t, f.Insert(1, 1, nil)) // and the table is still fine
	wantErr(t, tx.DropTable("clients"), ErrInUse)
	wantErr(t, f.AddRef("client", "clients", false), ErrSchema) // it already has one
	wantErr(t, f.AddRef("id", "clients", false), ErrSchema)     // without an index
	wantErr(t, f.AddRef("no", "clients", false), ErrSchema)
	wantErr(t, f.DropRef("id"), ErrSchema)
	must(t, f.DropRef("payer"))
	wantErr(t, f.AddRef("payer", "", false), ErrSchema)
	wantErr(t, f.AddRef("payer", "x", false), ErrSchema)
	must(t, f.DropIndex("payer"))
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
	wantErr(t, f.AddRef("payer", "clients", false), ErrNoRef)
	must(t, f.Insert(2, 1, 98)) // it was not set
	must(t, f.Update(1, 1, nil))
	must(t, f.Update(2, 1, 1))
	must(t, f.AddRef("payer", "clients", false))
	wantErr(t, f.Insert(3, 1, 98), ErrNoRef)
	must(t, tx.Commit())
	r := beginRead(t, p)
	wantErr(t, open(t, r, "invoices").AddRef("x", "y", false), ErrReadOnly)
	wantErr(t, open(t, r, "invoices").DropRef("client"), ErrReadOnly)
}

// Check must see a broken reference, which cannot be made with the API.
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
			tx.refs = map[string][]string{} // as if nobody referred to it
			err = c.Delete(1)
		}
		must(t, err)
		wantErr(t, tx.Check(nil), ErrCorrupt)
	}
}

// TestRefModel compares two tables that refer to each other, one of them also
// to itself, with a model.
func TestRefModel(t *testing.T) {
	for seed := int64(1); seed <= 30; seed++ {
		rng := rand.New(rand.NewSource(seed))
		p, _ := newPager(t, 512)
		type node struct{ parent, other any } // int64 keys, or nil
		nodes, others := map[int64]node{}, map[int64]any{}
		tx := begin(t, p)
		desc := rng.Intn(2) == 0
		n, err := tx.CreateTable(Def{
			Name: "nodes",
			Fields: []Field{{Name: "id", Kind: keyenc.Int64}, {Name: "parent", Kind: keyenc.Int64, Nullable: true},
				{Name: "other", Kind: keyenc.Int64, Nullable: true}},
			Key: []KeyField{{Name: "id", Desc: desc}},
			Indexes: []Index{{Name: "p", Fields: []KeyField{{Name: "parent", Desc: !desc}, {Name: "other"}}},
				{Name: "a", Fields: []KeyField{{Name: "other"}}}},
		})
		must(t, err)
		// The primary key of others is also a reference to nodes.
		a, err := tx.CreateTable(Def{
			Name:    "others",
			Fields:  []Field{{Name: "id", Kind: keyenc.Int64, Ref: "nodes"}, {Name: "n", Kind: keyenc.Int64, Nullable: true, Ref: "nodes"}},
			Key:     []KeyField{{Name: "id"}},
			Indexes: []Index{{Name: "n", Fields: []KeyField{{Name: "n"}}, Unique: true}},
		})
		must(t, err)
		must(t, n.AddRef("parent", "nodes", false))
		must(t, n.AddRef("other", "others", false))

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
				if v, ok := row.parent.(int64); ok && v != k {
					if _, ok := nodes[v]; !ok {
						want = ErrNoRef
					}
				}
				if v, ok := row.other.(int64); ok {
					if _, ok := others[v]; !ok {
						want = ErrNoRef
					}
				}
				if _, err := n.Get(k); (err == nil) != exists {
					t.Fatal(err)
				}
				if err := n.Upsert(k, row.parent, row.other); want != nil {
					wantErr(t, err, want)
				} else {
					must(t, err)
					nodes[k] = row
				}
			case 2:
				v := opt()
				var want error
				for k2, v2 := range others {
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
					others[k] = v
				}
			case 3:
				if rng.Intn(2) == 0 {
					var want error
					if _, ok := others[k]; !ok {
						want = ErrNotFound
					}
					for _, x := range nodes {
						if want == nil && x.other == any(k) {
							want = ErrInUse
						}
					}
					if err := a.Delete(k); want != nil {
						wantErr(t, err, want)
					} else {
						must(t, err)
						delete(others, k)
					}
					continue
				}
				var want error
				if _, ok := nodes[k]; !ok {
					want = ErrNotFound
				}
				for k2, x := range nodes {
					if want == nil && x.parent == any(k) && k2 != k {
						want = ErrInUse
					}
				}
				for k2, v := range others {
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
				n, a = open(t, tx, "nodes"), open(t, tx, "others")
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
			want = append(want, fmt.Sprint([]any{k, x.parent, x.other}))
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

// Within a transaction, creating and dropping tables changes who refers to
// whom.
func TestRefsChangeInsideTx(t *testing.T) {
	p, _ := newPager(t, 4096)
	tx, c := clientsTable(t, p)
	must(t, c.Delete(5)) // who refers to it has already been looked up: nobody
	d := invoices()
	d.Fields = d.Fields[:3]
	f, err := tx.CreateTable(d)
	must(t, err)
	must(t, f.Insert(1, 1, 2))
	wantErr(t, c.Delete(1), ErrInUse)
	wantErr(t, c.Delete(2), ErrInUse)
	must(t, tx.DropTable("invoices"))
	must(t, c.Delete(1))

	self := Def{Name: "tree",
		Fields:  []Field{{Name: "id", Kind: keyenc.Int64}, {Name: "parent", Kind: keyenc.Int64, Nullable: true, Ref: "tree"}},
		Key:     []KeyField{{Name: "id"}},
		Indexes: []Index{{Name: "parent", Fields: []KeyField{{Name: "parent"}}}},
	}
	a, err := tx.CreateTable(self)
	must(t, err)
	must(t, a.Insert(1, nil))
	must(t, a.Insert(2, 1))
	must(t, tx.DropTable("tree")) // only it refers to itself
	must(t, tx.Commit())
	checkFile(t, p)
}

// TestCascadeModel deletes in tables with random references, with Cascade and
// without, also in circles. The last one has the reference in the primary key.
func TestCascadeModel(t *testing.T) {
	names := []string{"a", "b", "c", "lines"}
	type id struct {
		table int
		k     [2]int64 // the second part, only in lines
	}
	type edge struct {
		to      int
		cascade bool
	}
	var restricted, cascaded int
	for seed := int64(1); seed <= 60; seed++ {
		rng := rand.New(rand.NewSource(seed))
		p, _ := newPager(t, 512)
		tx := begin(t, p)
		edges := make([][2]edge, len(names)) // of each r0 and r1 field
		for i, name := range names {
			d := Def{
				Name: name,
				Fields: []Field{{Name: "id", Kind: keyenc.Int64}, {Name: "r0", Kind: keyenc.Int64, Nullable: i != 3},
					{Name: "r1", Kind: keyenc.Int64, Nullable: true}, {Name: "text", Kind: keyenc.String}},
				Key: []KeyField{{Name: "id", Desc: rng.Intn(2) == 0}},
				Indexes: []Index{{Name: "x", Fields: []KeyField{{Name: "text"}}},
					{Name: "i1", Fields: []KeyField{{Name: "r1", Desc: rng.Intn(2) == 0}, {Name: "text"}}}},
			}
			if i == 3 {
				d.Key = []KeyField{{Name: "r0", Desc: rng.Intn(2) == 0}, {Name: "id"}}
			} else {
				d.Indexes = append(d.Indexes, Index{Name: "i0", Fields: []KeyField{{Name: "r0"}}})
			}
			_, err := tx.CreateTable(d)
			must(t, err)
		}
		for i := range names {
			for j := range 2 {
				edges[i][j] = edge{rng.Intn(3), rng.Intn(3) > 0}
				must(t, open(t, tx, names[i]).AddRef(fmt.Sprint("r", j), names[edges[i][j].to], edges[i][j].cascade))
			}
		}
		rows := map[id][2]any{}
		pk := func(x id) []any {
			if x.table == 3 {
				return []any{x.k[0], x.k[1]}
			}
			return []any{x.k[0]}
		}
		for step := range 400 {
			x := id{table: rng.Intn(4), k: [2]int64{int64(rng.Intn(15))}}
			tb := open(t, tx, names[x.table])
			if rng.Intn(5) > 0 {
				var r [2]any
				for j := range r {
					if rng.Intn(3) > 0 || x.table == 3 && j == 0 {
						r[j] = int64(rng.Intn(15))
					}
				}
				row := []any{x.k[0], r[0], r[1], fmt.Sprint(rng.Intn(5))}
				if x.table == 3 {
					x.k = [2]int64{r[0].(int64), x.k[0]}
				}
				ok := true
				for j, v := range r {
					if v != nil {
						to := id{table: edges[x.table][j].to, k: [2]int64{v.(int64)}}
						_, there := rows[to]
						ok = ok && (there || to == x)
					}
				}
				if err := tb.Upsert(row...); !ok {
					wantErr(t, err, ErrNoRef)
				} else {
					must(t, err)
					rows[x] = r
				}
				continue
			}
			if x.table == 3 {
				x.k[1] = int64(rng.Intn(15))
			}
			if _, ok := rows[x]; !ok {
				wantErr(t, tb.Delete(pk(x)...), ErrNotFound)
				continue
			}
			gone := map[id]bool{x: true}
			pks := [][]any{pk(x)}
			for y := range rows { // sometimes, more than one of the same table
				if y.table == x.table && rng.Intn(6) == 0 {
					gone[y] = true
					pks = append(pks, pk(y))
				}
			}
			asked := len(gone)
			refers := func(r [2]any, from, j int) bool {
				v, ok := r[j].(int64)
				return ok && gone[id{table: edges[from][j].to, k: [2]int64{v}}]
			}
			for grown := true; grown; {
				grown = false
				for y, r := range rows {
					for j := range r {
						if !gone[y] && edges[y.table][j].cascade && refers(r, y.table, j) {
							gone[y], grown = true, true
						}
					}
				}
			}
			inUse := false
			for y, r := range rows {
				for j := range r {
					inUse = inUse || !gone[y] && refers(r, y.table, j)
				}
			}
			if err := tb.DeleteAll(pks...); inUse {
				wantErr(t, err, ErrInUse)
				restricted++
			} else {
				must(t, err)
				for y := range gone {
					delete(rows, y)
				}
				cascaded += len(gone) - asked
			}
			if step%10 == 0 {
				must(t, tx.Check(nil))
			}
		}
		total := 0
		for i, name := range names {
			c, err := open(t, tx, name).Cursor("")
			must(t, err)
			for ok := c.First(); ok; ok = c.Next() {
				row, err := c.Row()
				must(t, err)
				x := id{table: i, k: [2]int64{row[0].(int64)}}
				if i == 3 {
					x.k = [2]int64{row[1].(int64), row[0].(int64)}
				}
				if r, ok := rows[x]; !ok || r != [2]any{row[1], row[2]} {
					t.Fatal(name, row, r)
				}
				total++
			}
		}
		if total != len(rows) {
			t.Fatal(total, len(rows))
		}
		must(t, tx.Commit())
		checkFile(t, p)
	}
	if restricted < 100 || cascaded < 100 {
		t.Fatalf("the test does not try enough: %d and %d", restricted, cascaded)
	}
}

func TestCascadeDefs(t *testing.T) {
	p, _ := newPager(t, 4096)
	tx, c := clientsTable(t, p)
	d := invoices()
	d.Fields = d.Fields[:3]
	d.Fields[0].Cascade = true
	_, err := tx.CreateTable(d)
	wantErr(t, err, ErrSchema) // Cascade without Ref
	d.Fields[0].Cascade, d.Fields[1].Cascade = false, true
	f, err := tx.CreateTable(d)
	must(t, err)
	must(t, f.Insert(1, 1, nil))
	must(t, f.Insert(2, 2, 1))
	must(t, tx.Commit())
	tx = begin(t, p) // the definition has been saved
	c, f = open(t, tx, "clients"), open(t, tx, "invoices")
	wantErr(t, tx.DropTable("clients"), ErrInUse)
	wantErr(t, c.Delete(1), ErrInUse) // it is the payer of 2
	must(t, c.Delete(2))
	must(t, c.Delete(1))
	_, err = f.Get(1, 1)
	wantErr(t, err, ErrNotFound)
	must(t, f.DropRef("client"))
	if d, _ := f.Def(); d.Fields[1].Cascade {
		t.Fatal("DropRef must remove Cascade")
	}
}

func TestRenameTable(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, cl := clientsTable(t, p)
	inv, err := tx.CreateTable(Def{
		Name: "invoices",
		Fields: []Field{
			{Name: "id", Kind: keyenc.Int64, Serial: true},
			{Name: "client", Kind: keyenc.Int64, Ref: "clients", Cascade: true},
			{Name: "previous", Kind: keyenc.Int64, Nullable: true, Ref: "invoices"},
		},
		Key: []KeyField{{Name: "id"}},
		Indexes: []Index{
			{Name: "client", Fields: []KeyField{{Name: "client"}}},
			{Name: "previous", Fields: []KeyField{{Name: "previous"}}},
		},
	})
	must(t, err)
	must(t, inv.Insert(nil, 1, nil))
	must(t, inv.Insert(nil, 1, 1))
	must(t, inv.Insert(nil, 2, nil))

	wantErr(t, tx.RenameTable("nothing", "x"), ErrNoTable)
	wantErr(t, tx.RenameTable("clients", "invoices"), ErrTableExists)
	wantErr(t, tx.RenameTable("clients", ""), ErrSchema)
	wantErr(t, tx.RenameTable("clients", "a\x00"), ErrSchema)
	must(t, tx.RenameTable("clients", "clients"))

	must(t, tx.RenameTable("clients", "customers"))
	must(t, tx.RenameTable("invoices", "bills"))
	_, err = tx.Table("clients")
	wantErr(t, err, ErrNoTable)
	if names, _ := tx.Tables(); !slices.Equal(names, []string{"bills", "customers"}) {
		t.Fatal(names)
	}
	// The tables that were open go on working, with the new name.
	if cl.meta.Name != "customers" || open(t, tx, "customers") != cl || open(t, tx, "bills") != inv {
		t.Fatal("the open tables have been lost")
	}
	must(t, inv.Insert(nil, 5, 3))
	wantErr(t, inv.Insert(nil, 99, nil), ErrNoRef)
	must(t, tx.Commit())
	checkFile(t, p)

	tx = begin(t, p)
	inv = open(t, tx, "bills")
	d, err := inv.Def()
	must(t, err)
	if d.Fields[1].Ref != "customers" || !d.Fields[1].Cascade || d.Fields[2].Ref != "bills" {
		t.Fatal(d.Fields)
	}
	if inv.LastSerial() != 4 {
		t.Fatal(inv.LastSerial())
	}
	wantErr(t, tx.DropTable("customers"), ErrInUse)
	// The cascade still works: client 1 takes its two invoices with it.
	must(t, open(t, tx, "customers").Delete(1))
	n := 0
	c, err := inv.Cursor("")
	must(t, err)
	for ok := c.First(); ok; ok = c.Next() {
		n++
	}
	if n != 2 {
		t.Fatal(n, "invoices left")
	}
	must(t, tx.Commit())
	checkFile(t, p)

	// In a transaction that is undone, the old names stay.
	tx = begin(t, p)
	must(t, tx.RenameTable("customers", "x"))
	must(t, tx.Rollback())
	tx = beginRead(t, p)
	open(t, tx, "customers")
	wantErr(t, tx.RenameTable("customers", "y"), ErrReadOnly)
}

func TestClear(t *testing.T) {
	p, _ := newPager(t, 512)
	tx, cl := clientsTable(t, p)
	inv, err := tx.CreateTable(Def{
		Name: "invoices",
		Fields: []Field{
			{Name: "id", Kind: keyenc.Int64, Serial: true},
			{Name: "client", Kind: keyenc.Int64, Nullable: true, Ref: "clients", Cascade: true},
			{Name: "previous", Kind: keyenc.Int64, Nullable: true, Ref: "invoices"},
		},
		Key: []KeyField{{Name: "id"}},
		Indexes: []Index{
			{Name: "client", Fields: []KeyField{{Name: "client", Desc: true}}},
			{Name: "previous", Fields: []KeyField{{Name: "previous"}}},
		},
	})
	must(t, err)
	for i := range 300 {
		var prev any
		if i > 0 {
			prev = int64(i)
		}
		must(t, inv.Insert(nil, nil, prev)) // a chain that refers to itself
	}
	must(t, cl.Clear()) // the invoices do not refer to any client
	must(t, cl.Insert(1, "Anna", "Girona", "A1"))
	must(t, inv.Insert(nil, 1, nil))
	err = cl.Clear()
	wantErr(t, err, ErrInUse) // also with Cascade
	must(t, tx.Commit())
	checkFile(t, p)

	tx = begin(t, p)
	cl, inv = open(t, tx, "clients"), open(t, tx, "invoices")
	must(t, inv.Clear())
	must(t, cl.Clear())
	for _, tb := range []*Table{cl, inv} {
		for _, index := range []string{"", "city", "taxid", "client", "previous"} {
			c, err := tb.Cursor(index)
			if errors.Is(err, ErrNoIndex) {
				continue
			}
			must(t, err)
			if c.First() || c.Err() != nil {
				t.Fatal(tb.meta.Name, index, "is not empty", c.Err())
			}
		}
	}
	id, err := inv.InsertSerial(nil, nil, nil)
	must(t, err)
	if id != 302 {
		t.Fatal("the numbering must go on:", id)
	}
	must(t, cl.Insert(1, "Anna", "Girona", "A1")) // the unique index is empty too
	must(t, tx.Commit())
	checkFile(t, p)

	tx = beginRead(t, p)
	wantErr(t, open(t, tx, "clients").Clear(), ErrReadOnly)
}
