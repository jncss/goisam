package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"go/token"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jncss/goisam"
)

// structOptions are the arguments of goisam struct.
type structOptions struct {
	path   string
	tables []string
	typed  bool
	pkg    string
	name   string
}

func parseStruct(args []string) (structOptions, error) {
	var o structOptions
	fs := flag.NewFlagSet("struct", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&o.typed, "typed", false, "")
	fs.StringVar(&o.pkg, "package", "main", "")
	fs.StringVar(&o.name, "name", "", "")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() < 1 {
		return o, fmt.Errorf("the file is missing")
	}
	o.path, o.tables = fs.Arg(0), fs.Args()[1:]
	if !token.IsIdentifier(o.pkg) {
		return o, fmt.Errorf("%q is not a valid package name", o.pkg)
	}
	if o.name == "" {
		base := filepath.Base(o.path)
		o.name = goName(strings.TrimSuffix(base, filepath.Ext(base)))
	} else if !token.IsIdentifier(o.name) || !token.IsExported(o.name) {
		return o, fmt.Errorf("%q is not a valid exported name", o.name)
	}
	return o, nil
}

// maxScan is how many records of each table are looked at to guess the types.
const maxScan = 100_000

// genTable is what is known of a table to write it in Go.
type genTable struct {
	def    goisam.Def
	typ    string            // name of the struct: Client
	field  string            // name of the Store in the struct of all: Clients
	goName map[string]string // field of the table -> field of the struct
	goType map[string]string // field of the table -> Go type
	guess  map[string]string // field of the table -> why its type was guessed
	json   map[string]bool
}

// genStruct writes the Go structs that the tables would have been made from.
func genStruct(db *goisam.DB, out io.Writer, o structOptions) error {
	var tables []*genTable
	err := db.View(func(tx *goisam.Tx) error {
		names := o.tables
		if len(names) == 0 {
			var err error
			if names, err = tx.Tables(); err != nil {
				return err
			}
		}
		for _, name := range names {
			t, err := tx.Table(name)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			gt, err := describe(t)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			tables = append(tables, gt)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(tables) == 0 {
		return fmt.Errorf("there are no tables")
	}
	g := &generator{o: o, tables: tables, used: map[string]bool{o.name: true}}
	src, err := g.write()
	if err != nil {
		return err
	}
	_, err = out.Write(src)
	return err
}

// describe reads the definition of a table and looks at its records to guess
// the types that the definition does not tell: json, and time.Time in the files
// from before Field.Time.
func describe(t *goisam.Table) (*genTable, error) {
	d, err := t.Def()
	if err != nil {
		return nil, err
	}
	gt := &genTable{def: d, goName: map[string]string{}, goType: map[string]string{},
		guess: map[string]string{}, json: map[string]bool{}}
	for _, f := range d.Fields {
		if strings.ContainsAny(f.Name, ",`") {
			return nil, fmt.Errorf("field %q: its name cannot be written in a tag", f.Name)
		}
		if f.Ref != "" && strings.ContainsAny(f.Ref, ",:`") {
			return nil, fmt.Errorf("field %q: the name of the table it refers to cannot be written in a tag", f.Name)
		}
	}
	for _, ix := range d.Indexes {
		if strings.ContainsAny(ix.Name, ",:`") {
			return nil, fmt.Errorf("index %q: its name cannot be written in a tag", ix.Name)
		}
	}

	// Which fields could be dates (int64) or JSON (string), and are not ruled
	// out by the definition.
	inKey := map[string]bool{}
	for _, k := range d.Key {
		inKey[k.Name] = true
	}
	for _, ix := range d.Indexes {
		for _, k := range ix.Fields {
			inKey[k.Name] = true
		}
	}
	dates, jsons := map[string]*int{}, map[string]*int{}
	for _, f := range d.Fields {
		switch {
		case f.Kind == goisam.Int64 && !f.Time && !f.Serial && f.Ref == "":
			dates[f.Name] = new(int)
		case f.Kind == goisam.String && !f.Nullable && !inKey[f.Name]:
			jsons[f.Name] = new(int)
		}
	}
	if len(dates)+len(jsons) > 0 {
		cols := t.Columns()
		c, err := t.Cursor("")
		if err != nil {
			return nil, err
		}
		for ok, n := c.First(), 0; ok && n < maxScan && len(dates)+len(jsons) > 0; ok, n = c.Next(), n+1 {
			row, err := c.Row()
			if err != nil {
				return nil, err
			}
			for i, v := range row {
				name := cols[i]
				if seen := dates[name]; seen != nil && v != nil {
					if x, _ := v.(int64); isDate(x) {
						*seen++
					} else {
						delete(dates, name)
					}
				}
				if seen := jsons[name]; seen != nil {
					if s, _ := v.(string); isJSON(s) {
						if s != "null" {
							*seen++
						}
					} else {
						delete(jsons, name)
					}
				}
			}
		}
		if err := c.Err(); err != nil {
			return nil, err
		}
	}

	used := map[string]bool{}
	for _, f := range d.Fields {
		name := unique(goName(f.Name), used)
		gt.goName[f.Name] = name
		var typ string
		switch {
		case f.Time:
			typ = "time.Time"
		case dates[f.Name] != nil && *dates[f.Name] > 0:
			typ, gt.guess[f.Name] = "time.Time", "all its values look like dates"
		case jsons[f.Name] != nil && *jsons[f.Name] > 0:
			typ, gt.guess[f.Name] = "json.RawMessage", "all its values are JSON: put the real type"
			gt.json[f.Name] = true
		default:
			typ = map[goisam.Kind]string{goisam.Int64: "int64", goisam.Uint64: "uint64", goisam.Float64: "float64",
				goisam.String: "string", goisam.Bytes: "[]byte", goisam.Bool: "bool"}[f.Kind]
		}
		if f.Nullable {
			typ = "*" + typ
		}
		gt.goType[f.Name] = typ
	}
	return gt, nil
}

var (
	zeroTime = time.Time{}.UnixMicro()
	minDate  = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC).UnixMicro()
	maxDate  = time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC).UnixMicro()
)

// isDate tells whether an int64 looks like a time.Time: the zero one, or one
// between 1900 and 2200 that is not a small number (as a date, those would be a
// few days around 1970).
func isDate(v int64) bool {
	const small = 1e11 // a little more than a day, in microseconds
	return v == zeroTime || v >= minDate && v < maxDate && (v > small || v < -small)
}

// isJSON tells whether a string is a JSON object or array, or null.
func isJSON(s string) bool {
	if s == "null" {
		return true
	}
	t := strings.TrimSpace(s)
	return (strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")) && json.Valid([]byte(t))
}

// initialisms are written in capitals in Go names, as golint does.
var initialisms = map[string]bool{"id": true, "url": true, "uri": true, "http": true, "https": true, "json": true,
	"xml": true, "html": true, "api": true, "uuid": true, "ip": true, "sql": true, "cpu": true, "ui": true,
	"utf8": true, "ascii": true, "tcp": true, "udp": true, "dns": true, "eof": true, "ttl": true, "vat": true}

// goName makes an exported Go name from the name of a table or a field:
// tax_id gives TaxID.
func goName(s string) string {
	var b strings.Builder
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if initialisms[strings.ToLower(w)] {
			b.WriteString(strings.ToUpper(w))
			continue
		}
		r := []rune(w)
		b.WriteString(strings.ToUpper(string(r[0])) + string(r[1:]))
	}
	name := b.String()
	if name == "" || !unicode.IsLetter([]rune(name)[0]) || !token.IsExported(name) {
		name = "X" + name
	}
	return name
}

// singular takes the s off a plural in English: clients gives client,
// cities city and boxes box. It does not need to be right: it is only the
// name of a type.
func singular(s string) string {
	low := strings.ToLower(s)
	switch {
	case strings.HasSuffix(low, "ies") && len(s) > 4:
		return s[:len(s)-3] + "y"
	case strings.HasSuffix(low, "sses"), strings.HasSuffix(low, "xes"), strings.HasSuffix(low, "ches"),
		strings.HasSuffix(low, "shes"), strings.HasSuffix(low, "zes"):
		return s[:len(s)-2]
	case strings.HasSuffix(low, "s") && !strings.HasSuffix(low, "ss") && len(s) > 3:
		return s[:len(s)-1]
	}
	return s
}

// unique adds a number to name if it is already used, and marks it as used.
func unique(name string, used map[string]bool) string {
	n := name
	for i := 2; used[n]; i++ {
		n = name + strconv.Itoa(i)
	}
	used[n] = true
	return n
}

// lowerName makes a parameter name from a Go name: TaxID gives taxID.
func lowerName(s string) string {
	r := []rune(s)
	i := 0
	for i < len(r) && unicode.IsUpper(r[i]) {
		i++
	}
	if i > 1 && i < len(r) {
		i-- // TaxIDNumber: the N goes with Number
	}
	for j := range max(i, 1) {
		r[j] = unicode.ToLower(r[j])
	}
	name := string(r)
	if token.IsKeyword(name) || name == "d" {
		name += "_"
	}
	return name
}

// generator writes the Go code.
type generator struct {
	o       structOptions
	tables  []*genTable
	used    map[string]bool // names of the package: types and constants
	methods map[string]bool // names of the struct with all: fields and methods
	b       bytes.Buffer
	imports map[string]bool
}

func (g *generator) p(format string, args ...any) { fmt.Fprintf(&g.b, format, args...) }

func (g *generator) write() ([]byte, error) {
	g.imports = map[string]bool{"github.com/jncss/goisam": true}
	// Tables is the field that goisam.Tables adds, and the others are its methods.
	g.methods = map[string]bool{"Tables": true}
	for _, m := range []string{"Update", "View", "UpdateContext", "ViewContext", "With"} {
		g.methods[m] = true
	}
	for _, t := range g.tables {
		t.typ = unique(goName(singular(t.def.Name)), g.used)
		t.field = unique(goName(t.def.Name), g.methods)
	}

	for _, t := range g.tables {
		g.writeStruct(t)
	}
	g.p("// %s has all the tables. Open it with goisam.OpenAll[%s](db).\n", g.o.name, g.o.name)
	g.p("type %s struct {\n\tgoisam.Tables[%s]\n", g.o.name, g.o.name)
	for _, t := range g.tables {
		g.p("\t%s *goisam.Store[%s] `goisam:%s`\n", t.field, t.typ, strconv.Quote(t.def.Name))
	}
	g.p("}\n")
	if g.o.typed {
		g.writeTyped()
	}
	code := g.b.Bytes()

	var head bytes.Buffer
	fmt.Fprintf(&head, "// Generated by goisam struct from %s. It is a starting point: the names of\n", filepath.Base(g.o.path))
	fmt.Fprintf(&head, "// the types and of the fields can be changed, but not the tags.\n\n")
	fmt.Fprintf(&head, "package %s\n\nimport (\n", g.o.pkg)
	paths := make([]string, 0, len(g.imports))
	for p := range g.imports {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		if !strings.Contains(p, ".") {
			fmt.Fprintf(&head, "\t%q\n", p) // the standard library first
		}
	}
	head.WriteString("\n")
	for _, p := range paths {
		if strings.Contains(p, ".") {
			fmt.Fprintf(&head, "\t%q\n", p)
		}
	}
	head.WriteString(")\n\n")
	src := append(head.Bytes(), code...)
	out, err := format.Source(src)
	if err != nil {
		return nil, fmt.Errorf("the generated code is not valid Go (%v):\n%s", err, src)
	}
	return out, nil
}

// position returns where the field is in the key, from 1, or 0.
func position(key []goisam.KeyField, field string) int {
	return slices.IndexFunc(key, func(k goisam.KeyField) bool { return k.Name == field }) + 1
}

// needsPositions tells whether the fields of a key are not in the order of
// the struct, and so they need :1, :2...
func needsPositions(d goisam.Def, key []goisam.KeyField) bool {
	last := -1
	for _, k := range key {
		at := slices.IndexFunc(d.Fields, func(f goisam.Field) bool { return f.Name == k.Name })
		if at < last {
			return true
		}
		last = at
	}
	return false
}

func (g *generator) writeStruct(t *genTable) {
	d := t.def
	g.p("// %s is a record of the table %q.\n", t.typ, d.Name)
	g.p("type %s struct {\n", t.typ)
	keyPos := needsPositions(d, d.Key)
	for _, f := range d.Fields {
		opts := []string{f.Name}
		part := func(pos int, withPos bool, k goisam.KeyField) string {
			s := ""
			if withPos {
				s += ":" + strconv.Itoa(pos)
			}
			if k.Desc {
				s += ":desc"
			}
			if k.Text {
				s += ":text"
			}
			return s
		}
		if p := position(d.Key, f.Name); p > 0 {
			opts = append(opts, "key"+part(p, keyPos, d.Key[p-1]))
		}
		if f.Serial {
			opts = append(opts, "serial")
		}
		for _, ix := range d.Indexes {
			p := position(ix.Fields, f.Name)
			if p == 0 {
				continue
			}
			kw := "index"
			if ix.Unique {
				kw = "unique"
			}
			if len(ix.Fields) > 1 || ix.Name != f.Name {
				kw += "=" + ix.Name
			}
			opts = append(opts, kw+part(p, needsPositions(d, ix.Fields), ix.Fields[p-1]))
		}
		if t.json[f.Name] {
			opts = append(opts, "json")
		}
		if f.Ref != "" {
			ref := "ref=" + f.Ref
			if f.Cascade {
				ref += ":cascade"
			}
			opts = append(opts, ref)
		}
		typ := t.goType[f.Name]
		if strings.Contains(typ, "time.") {
			g.imports["time"] = true
		}
		if strings.Contains(typ, "json.") {
			g.imports["encoding/json"] = true
		}
		g.p("\t%s %s `goisam:%s`", t.goName[f.Name], typ, strconv.Quote(strings.Join(opts, ",")))
		if why := t.guess[f.Name]; why != "" {
			g.p(" // %s", why)
		}
		g.p("\n")
	}
	g.p("}\n\n")
}

// param is a parameter of a generated method.
type param struct {
	name, typ string
}

// params gives the parameters for the fields of a key, with their type without
// a pointer.
func (t *genTable) params(key []goisam.KeyField) []param {
	ps := make([]param, len(key))
	used := map[string]bool{}
	for i, k := range key {
		typ := strings.TrimPrefix(t.goType[k.Name], "*")
		ps[i] = param{unique(lowerName(t.goName[k.Name]), used), typ}
	}
	return ps
}

func declare(ps []param) string {
	s := make([]string, len(ps))
	for i, p := range ps {
		s[i] = p.name + " " + p.typ
	}
	return strings.Join(s, ", ")
}

func names(ps []param) string {
	s := make([]string, len(ps))
	for i, p := range ps {
		s[i] = p.name
	}
	return strings.Join(s, ", ")
}

// method returns a name for a method that is not used yet, or "" if it is.
func (g *generator) method(name string) string {
	if g.methods[name] {
		return ""
	}
	g.methods[name] = true
	return name
}

func (g *generator) writeTyped() {
	r := g.o.name
	g.p("\n// The names of the tables and of their indexes.\nconst (\n")
	for _, t := range g.tables {
		g.p("\t%s = %q\n", unique("Table"+t.field, g.used), t.def.Name)
		for _, ix := range t.def.Indexes {
			g.p("\t%s = %q\n", unique("Index"+t.field+goName(ix.Name), g.used), ix.Name)
		}
	}
	g.p(")\n")

	byName := map[string]*genTable{}
	for _, t := range g.tables {
		byName[t.def.Name] = t
	}
	for _, t := range g.tables {
		key := t.params(t.def.Key)
		m := g.method(t.typ)
		if m == "" {
			m = g.method("Get" + t.typ) // the table has the same name as its type
		}
		if m != "" {
			g.p("\n// %s returns the record of %s with this key, or goisam.ErrNotFound.\n", m, t.def.Name)
			g.p("func (d *%s) %s(%s) (%s, error) { return d.%s.Get(%s) }\n", r, m, declare(key), t.typ, t.field, names(key))
		}
		if m := g.method(t.typ + "Exists"); m != "" {
			g.p("\n// %s tells whether there is a record of %s with this key.\n", m, t.def.Name)
			g.p("func (d *%s) %s(%s) (bool, error) { return d.%s.Exists(%s) }\n", r, m, declare(key), t.field, names(key))
		}
		if m := g.method("Delete" + t.typ); m != "" {
			g.p("\n// %s deletes the record of %s with this key.\n", m, t.def.Name)
			g.p("func (d *%s) %s(%s) error { return d.%s.Delete(%s) }\n", r, m, declare(key), t.field, names(key))
		}
		// The queries: by the beginning of the primary key, and by each index.
		type query struct {
			index  string
			fields []goisam.KeyField
		}
		var queries []query
		for n := 1; n < len(t.def.Key); n++ {
			queries = append(queries, query{"", t.def.Key[:n]})
		}
		for _, ix := range t.def.Indexes {
			for n := 1; n <= len(ix.Fields); n++ {
				queries = append(queries, query{ix.Name, ix.Fields[:n]})
			}
		}
		for _, q := range queries {
			m := t.field + "By"
			for _, k := range q.fields {
				m += t.goName[k.Name]
			}
			if m = g.method(m); m == "" {
				continue // another index begins the same way
			}
			ps := t.params(q.fields)
			index := strconv.Quote(q.index)
			if q.index == "" {
				g.p("\n// %s selects the records of %s by the beginning of their key.\n", m, t.def.Name)
			} else {
				g.p("\n// %s selects the records of %s by the index %s.\n", m, t.def.Name, index)
			}
			g.p("func (d *%s) %s(%s) goisam.Query[%s] { return d.%s.By(%s).Eq(%s) }\n",
				r, m, declare(ps), t.typ, t.field, index, names(ps))
		}
		// The references, in both directions.
		for _, f := range t.def.Fields {
			to := byName[f.Ref]
			if to == nil {
				continue
			}
			field := t.goName[f.Name]
			if m := g.method(t.typ + field); m != "" {
				g.p("\n// %s returns the record of %s that r refers to with %s.\n", m, to.def.Name, field)
				if strings.HasPrefix(t.goType[f.Name], "*") {
					g.p("// If it refers to none, it returns goisam.ErrNotFound.\n")
					g.p("func (d *%s) %s(r *%s) (%s, error) {\n\tif r.%s == nil {\n\t\treturn %s{}, goisam.ErrNotFound\n\t}\n\treturn d.%s.Get(*r.%s)\n}\n",
						r, m, t.typ, to.typ, field, to.typ, to.field, field)
				} else {
					g.p("func (d *%s) %s(r *%s) (%s, error) { return d.%s.Get(r.%s) }\n", r, m, t.typ, to.typ, to.field, field)
				}
			}
			index, ok := "", t.def.Key[0].Name == f.Name
			for _, ix := range t.def.Indexes {
				if !ok && ix.Fields[0].Name == f.Name && !ix.Fields[0].Text {
					index, ok = ix.Name, true
				}
			}
			if !ok {
				continue
			}
			m := g.method(to.typ + t.field)
			if m == "" {
				if m = g.method(to.typ + t.field + "By" + field); m == "" {
					continue
				}
			}
			ps := t.params([]goisam.KeyField{{Name: f.Name}})
			g.p("\n// %s selects the records of %s whose %s is this key of %s.\n", m, t.def.Name, field, to.def.Name)
			g.p("func (d *%s) %s(%s) goisam.Query[%s] { return d.%s.By(%q).Eq(%s) }\n",
				r, m, declare(ps), t.typ, t.field, index, names(ps))
		}
	}
}
