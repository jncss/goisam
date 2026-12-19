package goisam

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

const tagName = "goisam"

// model és el que s'ha entès d'una estructura i dels seus tags.
type model struct {
	typ    reflect.Type
	fields []modelField
	byName map[string]int
	serial int // posició a fields, o -1
	def    Def
}

type modelField struct {
	name string
	path []int // per a reflect.Value.FieldByIndex
	typ  reflect.Type
	json bool
}

var timeType = reflect.TypeFor[time.Time]()

// keyPart és un camp d'una clau abans d'ordenar-la per posició.
type keyPart struct {
	KeyField
	pos int
}

func newModel(table string, typ reflect.Type) (*model, error) {
	if typ.Kind() != reflect.Struct || typ == timeType {
		return nil, fmt.Errorf("%w: %v no és una estructura", ErrSchema, typ)
	}
	m := &model{typ: typ, byName: map[string]int{}, serial: -1, def: Def{Name: table}}
	var key []keyPart
	type indexParts struct {
		Index
		parts []keyPart
	}
	var indexes []*indexParts

	var walk func(t reflect.Type, path []int) error
	walk = func(t reflect.Type, path []int) error {
		for i := range t.NumField() {
			sf := t.Field(i)
			tag, hasTag := sf.Tag.Lookup(tagName)
			if tag == "-" {
				continue
			}
			fail := func(format string, args ...any) error {
				return fmt.Errorf("%w: camp %v.%s: %s", ErrSchema, typ, sf.Name, fmt.Sprintf(format, args...))
			}
			p := append(slices.Clone(path), i)
			if sf.Anonymous && !hasTag && sf.Type.Kind() == reflect.Struct && sf.Type != timeType {
				if err := walk(sf.Type, p); err != nil {
					return err
				}
				continue
			}
			if !sf.IsExported() {
				if hasTag {
					return fail("té tag però no és exportat")
				}
				continue
			}

			name, opts, _ := strings.Cut(tag, ",")
			if name == "" {
				name = sf.Name
			}
			if _, dup := m.byName[name]; dup {
				return fail("el nom %q està repetit", name)
			}
			f := modelField{name: name, path: p, typ: sf.Type}
			col := Field{Name: name}
			inKey := false
			for _, opt := range strings.Split(opts, ",") {
				if opt == "" && opts == "" {
					continue
				}
				o, err := parseOption(opt)
				if err != nil {
					return fail("%v", err)
				}
				part := keyPart{KeyField{Name: name, Desc: o.desc, Text: o.text}, o.pos}
				switch o.name {
				case "key":
					inKey = true
					key = append(key, part)
				case "index", "unique":
					inKey = true
					ixName := cmp.Or(o.arg, name)
					at := slices.IndexFunc(indexes, func(ix *indexParts) bool { return ix.Name == ixName })
					if at < 0 {
						at = len(indexes)
						indexes = append(indexes, &indexParts{Index: Index{Name: ixName, Unique: o.name == "unique"}})
					}
					ix := indexes[at]
					if ix.Unique != (o.name == "unique") {
						return fail("l'índex %q és alhora index i unique", ixName)
					}
					if o.text && (f.json || kindOf(elem(sf.Type)) != String) {
						return fail("text només és per als camps string")
					}
					ix.parts = append(ix.parts, part)
				case "serial":
					if k := sf.Type.Kind(); k != reflect.Int64 && k != reflect.Int {
						return fail("un camp serial ha de ser int o int64")
					}
					if m.serial >= 0 {
						return fail("ja hi ha un altre camp serial")
					}
					col.Serial = true
					m.serial = len(m.fields)
				case "json":
					f.json = true
				case "ref":
					if col.Ref != "" {
						return fail("té més d'un ref")
					}
					col.Ref, col.Cascade = o.arg, o.cascade
				}
			}
			if f.json {
				if inKey || col.Serial {
					return fail("un camp json no pot ser de cap clau")
				}
				col.Kind = String
			} else {
				base := sf.Type
				if base.Kind() == reflect.Pointer {
					base, col.Nullable = base.Elem(), true
				}
				if col.Kind = kindOf(base); col.Kind == 0 {
					return fail("el tipus %v no es pot desar directament; fes servir l'opció json", sf.Type)
				}
			}
			m.byName[name] = len(m.fields)
			m.fields = append(m.fields, f)
			m.def.Fields = append(m.def.Fields, col)
		}
		return nil
	}
	if err := walk(typ, nil); err != nil {
		return nil, err
	}
	if len(key) == 0 {
		return nil, fmt.Errorf("%w: %v no té cap camp amb l'opció key", ErrSchema, typ)
	}
	m.def.Key = sortParts(key)
	for _, ix := range indexes {
		ix.Fields = sortParts(ix.parts)
		m.def.Indexes = append(m.def.Indexes, ix.Index)
	}
	for _, f := range m.def.Fields {
		if f.Ref != "" && m.def.Key[0].Name != f.Name &&
			!slices.ContainsFunc(m.def.Indexes, func(ix Index) bool { return ix.Fields[0].Name == f.Name && !ix.Fields[0].Text }) {
			return nil, fmt.Errorf("%w: %v: el camp %q té ref i li cal un índex sense text: afegeix-hi index", ErrSchema, typ, f.Name)
		}
	}
	return m, nil
}

// sortParts ordena els camps d'una clau per la posició donada. Els que no en
// tenen (0) conserven l'ordre de l'estructura i van al davant.
func sortParts(parts []keyPart) []KeyField {
	slices.SortStableFunc(parts, func(a, b keyPart) int { return cmp.Compare(a.pos, b.pos) })
	out := make([]KeyField, len(parts))
	for i, p := range parts {
		out[i] = p.KeyField
	}
	return out
}

type option struct {
	name, arg string
	pos       int
	desc      bool
	cascade   bool
	text      bool
}

// parseOption llegeix nom[=arg][:posició][:desc][:text] o ref=taula[:cascade].
func parseOption(s string) (option, error) {
	parts := strings.Split(s, ":")
	var o option
	var hasArg bool
	o.name, o.arg, hasArg = strings.Cut(parts[0], "=")
	isIndex := o.name == "index" || o.name == "unique"
	switch {
	case o.name == "ref":
		o.cascade = len(parts) == 2 && parts[1] == "cascade"
		if o.arg == "" || len(parts) > 1 && !o.cascade {
			return o, fmt.Errorf("opció mal escrita %q: ha de ser ref=taula o ref=taula:cascade", s)
		}
		return o, nil
	case !isIndex && !slices.Contains([]string{"key", "serial", "json"}, o.name):
		return o, fmt.Errorf("opció desconeguda %q", s)
	case hasArg && (!isIndex || o.arg == ""), len(parts) > 1 && !isIndex && o.name != "key":
		return o, fmt.Errorf("opció mal escrita %q", s)
	}
	for _, p := range parts[1:] {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && o.pos == 0 {
			o.pos = n
		} else if p == "desc" && !o.desc {
			o.desc = true
		} else if p == "text" && !o.text && isIndex {
			o.text = true
		} else {
			return o, fmt.Errorf("opció mal escrita %q", s)
		}
	}
	return o, nil
}

// elem retorna a què apunta t, si és un punter.
func elem(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// kindOf retorna el tipus de camp que correspon a un tipus de Go, o 0.
func kindOf(t reflect.Type) Kind {
	if t == timeType {
		return Int64
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return Int64
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return Uint64
	case reflect.Float32, reflect.Float64:
		return Float64
	case reflect.String:
		return String
	case reflect.Bool:
		return Bool
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return Bytes
		}
	}
	return 0
}

// toValue converteix un valor de Go al que es desa. Retorna false si el tipus
// no és admès.
func toValue(v reflect.Value) (any, bool) {
	if !v.IsValid() {
		return nil, true
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, true
		}
		v = v.Elem()
	}
	if v.Type() == timeType {
		return v.Interface().(time.Time).UnixMicro(), true
	}
	switch kindOf(v.Type()) {
	case Int64:
		return v.Int(), true
	case Uint64:
		return v.Uint(), true
	case Float64:
		return v.Float(), true
	case String:
		return v.String(), true
	case Bool:
		return v.Bool(), true
	case Bytes:
		return v.Bytes(), true
	}
	return nil, false
}

func (f *modelField) encode(v reflect.Value) (any, error) {
	if f.json {
		b, err := json.Marshal(v.Interface())
		if err != nil {
			return nil, fmt.Errorf("%w: camp %q: %w", ErrBadRow, f.name, err)
		}
		return string(b), nil
	}
	x, _ := toValue(v) // newModel ja ha comprovat el tipus
	return x, nil
}

// decode posa a dst un valor llegit de la taula.
func (f *modelField) decode(dst reflect.Value, v any) error {
	fail := func(why string) error {
		return fmt.Errorf("%w: el camp %q és %v i a la taula hi ha %T: %s", ErrSchema, f.name, f.typ, v, why)
	}
	if f.json {
		s, ok := v.(string)
		if !ok {
			return fail("no és json")
		}
		if err := json.Unmarshal([]byte(s), dst.Addr().Interface()); err != nil {
			return fail(err.Error())
		}
		return nil
	}
	if dst.Kind() == reflect.Pointer {
		if v == nil {
			return nil // ja és nil
		}
		dst.Set(reflect.New(dst.Type().Elem()))
		dst = dst.Elem()
	}
	ok, fits := false, true
	switch x := v.(type) {
	case int64:
		if dst.Type() == timeType {
			dst.Set(reflect.ValueOf(time.UnixMicro(x).UTC()))
			return nil
		}
		if ok = dst.CanInt(); ok {
			fits = !dst.OverflowInt(x)
			dst.SetInt(x)
		}
	case uint64:
		if ok = dst.CanUint(); ok {
			fits = !dst.OverflowUint(x)
			dst.SetUint(x)
		}
	case float64:
		if ok = dst.CanFloat(); ok {
			dst.SetFloat(x)
		}
	case string:
		if ok = dst.Kind() == reflect.String; ok {
			dst.SetString(x)
		}
	case bool:
		if ok = dst.Kind() == reflect.Bool; ok {
			dst.SetBool(x)
		}
	case []byte:
		if ok = kindOf(dst.Type()) == Bytes; ok {
			dst.SetBytes(x)
		}
	}
	if !ok {
		return fail("el tipus no coincideix")
	}
	if !fits {
		return fail("el valor no hi cap")
	}
	return nil
}

// prefixOf és l'últim valor de Query.Prefix.
type prefixOf struct{ v any }

// arg converteix un valor de cerca al tipus del camp. Els números es poden
// donar en qualsevol tipus enter mentre el valor hi càpiga, perquè Get(1)
// funcioni també amb un camp uint o float.
func arg(v any, kind Kind) (any, error) {
	if p, ok := v.(Prefix); ok {
		v = prefixOf{string(p)}
	}
	if p, ok := v.(prefixOf); ok {
		x, _ := toValue(reflect.ValueOf(p.v))
		s, ok := x.(string)
		if !ok {
			return nil, fmt.Errorf("%w: Prefix vol un text, i no un %T", ErrKeyType, p.v)
		}
		return Prefix(s), nil
	}
	x, ok := toValue(reflect.ValueOf(v))
	if !ok {
		return nil, fmt.Errorf("%w: no es pot cercar un valor %T", ErrKeyType, v)
	}
	switch n := x.(type) {
	case int64:
		if kind == Uint64 && n >= 0 {
			return uint64(n), nil
		}
		if kind == Float64 {
			return float64(n), nil
		}
	case uint64:
		if kind == Int64 && n <= math.MaxInt64 {
			return int64(n), nil
		}
		if kind == Float64 {
			return float64(n), nil
		}
	}
	return x, nil
}

// args converteix els valors de cerca d'un índex ("" = clau primària).
func (m *model) args(index string, vals []any) ([]any, error) {
	var key []KeyField
	if index != "" {
		if i := slices.IndexFunc(m.def.Indexes, func(ix Index) bool { return ix.Name == index }); i >= 0 {
			key = slices.Clone(m.def.Indexes[i].Fields)
		}
	}
	if index == "" || key != nil {
		key = append(key, m.def.Key...)
	}
	out := make([]any, len(vals))
	for i, v := range vals {
		var kind Kind
		if i < len(key) {
			kind = m.def.Fields[m.byName[key[i].Name]].Kind
		}
		var err error
		if out[i], err = arg(v, kind); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// sync crea la taula o la posa d'acord amb l'estructura.
func (m *model) sync(tx *Tx) error {
	if err := m.syncTable(tx); err != nil {
		return err
	}
	return m.syncRefs(tx)
}

// syncRefs afegeix les referències que falten. Va a part perquè, en obrir
// diverses taules alhora, primer hi han de ser totes.
func (m *model) syncRefs(tx *Tx) error {
	if !slices.ContainsFunc(m.def.Fields, func(f Field) bool { return f.Ref != "" }) {
		return nil
	}
	t, err := tx.Table(m.def.Name)
	if err != nil {
		return err
	}
	have, err := t.Def()
	if err != nil {
		return err
	}
	for _, f := range m.def.Fields {
		at := slices.IndexFunc(have.Fields, func(h Field) bool { return h.Name == f.Name })
		if f.Ref != "" && have.Fields[at].Ref == "" {
			if err := t.AddRef(f.Name, f.Ref, f.Cascade); err != nil {
				return err
			}
		}
	}
	return nil
}

// syncTable fa tot el que no són referències noves.
func (m *model) syncTable(tx *Tx) error {
	names, err := tx.Tables()
	if err != nil {
		return err
	}
	if !slices.Contains(names, m.def.Name) {
		def := m.def
		def.Fields = slices.Clone(def.Fields)
		for i := range def.Fields {
			def.Fields[i].Ref, def.Fields[i].Cascade = "", false
		}
		_, err := tx.CreateTable(def)
		return err
	}
	t, err := tx.Table(m.def.Name)
	if err != nil {
		return err
	}
	have, err := t.Def()
	if err != nil {
		return err
	}
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%w: la taula %q no encaixa amb %v: %s", ErrSchema, m.def.Name, m.typ, fmt.Sprintf(format, args...))
	}
	if !slices.Equal(have.Key, m.def.Key) {
		return fail("la clau primària és diferent")
	}
	for i, f := range m.def.Fields {
		ref, cascade := f.Ref, f.Cascade
		f.Ref, f.Cascade = "", false // ho fa syncRefs
		at := slices.IndexFunc(have.Fields, func(h Field) bool { return h.Name == f.Name })
		if at < 0 {
			if f.Serial {
				return fail("no es pot afegir el camp serial %q a una taula que ja existeix", f.Name)
			}
			if !f.Nullable {
				// Els registres que ja hi ha prenen el valor zero de Go.
				if f.Default, err = m.fields[i].encode(reflect.Zero(m.fields[i].typ)); err != nil {
					return err
				}
			}
			if err := t.AddField(f); err != nil {
				return err
			}
			continue
		}
		switch h := have.Fields[at]; {
		case h.Kind != f.Kind:
			return fail("el camp %q és %v i a la taula és %v", f.Name, f.Kind, h.Kind)
		case h.Nullable != f.Nullable:
			return fail("el camp %q no coincideix en si admet NULL (punter)", f.Name)
		case h.Serial != f.Serial:
			return fail("el camp %q no coincideix en si és serial", f.Name)
		case h.Ref != "" && (h.Ref != ref || h.Cascade != cascade):
			if err := t.DropRef(f.Name); err != nil {
				return err
			}
			have.Fields[at].Ref = ""
		}
	}
	// Els índexs que sobren s'esborren, tret que siguin de camps que aquesta
	// estructura no coneix.
	for _, h := range have.Indexes {
		known := !slices.ContainsFunc(h.Fields, func(k KeyField) bool { _, ok := m.byName[k.Name]; return !ok })
		same := slices.ContainsFunc(m.def.Indexes, func(ix Index) bool { return equalIndex(ix, h) })
		replaced := slices.ContainsFunc(m.def.Indexes, func(ix Index) bool { return ix.Name == h.Name })
		if !same && (known || replaced) {
			// Si el primer camp té una referència, potser necessita aquest índex.
			// syncRefs la tornarà a posar.
			at := slices.IndexFunc(have.Fields, func(f Field) bool { return f.Name == h.Fields[0].Name })
			if _, ok := m.byName[h.Fields[0].Name]; ok && have.Fields[at].Ref != "" {
				if err := t.DropRef(h.Fields[0].Name); err != nil {
					return err
				}
				have.Fields[at].Ref = ""
			}
			if err := t.DropIndex(h.Name); err != nil {
				return err
			}
		}
	}
	for _, ix := range m.def.Indexes {
		if !slices.ContainsFunc(have.Indexes, func(h Index) bool { return equalIndex(ix, h) }) {
			if err := t.AddIndex(ix); err != nil {
				return err
			}
		}
	}
	return nil
}

func equalIndex(a, b Index) bool {
	return a.Name == b.Name && a.Unique == b.Unique && slices.Equal(a.Fields, b.Fields)
}
