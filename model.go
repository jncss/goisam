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
	"sync/atomic"
	"time"
)

const tagName = "goisam"

// model is what has been understood from a struct and its tags.
type model struct {
	typ      reflect.Type
	fields   []modelField
	byName   map[string]int
	previous map[string]bool // the names in was
	serial   int             // position in fields, or -1
	def      Def
	last     atomic.Pointer[columnMap] // the last result of columns
}

// columnMap tells which field of a model each field of a table is.
type columnMap struct {
	names []string // Table.Columns
	cols  []int
}

type modelField struct {
	name string
	path []int // for reflect.Value.FieldByIndex
	typ  reflect.Type
	json bool
	was  []string // previous names
}

var timeType = reflect.TypeFor[time.Time]()

// keyPart is a field of a key before sorting it by position.
type keyPart struct {
	KeyField
	pos int
}

func newModel(table string, typ reflect.Type) (*model, error) {
	if typ.Kind() != reflect.Struct || typ == timeType {
		return nil, fmt.Errorf("%w: %v is not a struct", ErrSchema, typ)
	}
	m := &model{typ: typ, byName: map[string]int{}, previous: map[string]bool{}, serial: -1, def: Def{Name: table}}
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
				return fmt.Errorf("%w: field %v.%s: %s", ErrSchema, typ, sf.Name, fmt.Sprintf(format, args...))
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
					return fail("it has a tag but is not exported")
				}
				continue
			}

			name, opts, _ := strings.Cut(tag, ",")
			if name == "" {
				name = sf.Name
			}
			if _, dup := m.byName[name]; dup {
				return fail("the name %q is repeated", name)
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
						return fail("index %q is both index and unique", ixName)
					}
					if o.text && (f.json || kindOf(elem(sf.Type)) != String) {
						return fail("text is only for string fields")
					}
					ix.parts = append(ix.parts, part)
				case "serial":
					if k := sf.Type.Kind(); k != reflect.Int64 && k != reflect.Int {
						return fail("a serial field must be int or int64")
					}
					if m.serial >= 0 {
						return fail("there is already another serial field")
					}
					col.Serial = true
					m.serial = len(m.fields)
				case "json":
					f.json = true
				case "was":
					f.was = append(f.was, o.arg)
				case "ref":
					if col.Ref != "" {
						return fail("it has more than one ref")
					}
					col.Ref, col.Cascade = o.arg, o.cascade
				}
			}
			if f.json {
				if inKey || col.Serial {
					return fail("a json field cannot be in any key")
				}
				col.Kind = String
			} else {
				base := sf.Type
				if base.Kind() == reflect.Pointer {
					base, col.Nullable = base.Elem(), true
				}
				if col.Kind = kindOf(base); col.Kind == 0 {
					return fail("type %v cannot be stored directly; use the json option", sf.Type)
				}
				col.Time = base == timeType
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
	for _, f := range m.fields {
		for _, old := range f.was {
			if _, ok := m.byName[old]; ok {
				return nil, fmt.Errorf("%w: %v: was=%s in field %q: there is still a field with that name", ErrSchema, typ, old, f.name)
			}
			if m.previous[old] {
				return nil, fmt.Errorf("%w: %v: was=%s is there twice", ErrSchema, typ, old)
			}
			m.previous[old] = true
		}
	}
	if len(key) == 0 {
		return nil, fmt.Errorf("%w: %v has no field with the key option", ErrSchema, typ)
	}
	m.def.Key = sortParts(key)
	for _, ix := range indexes {
		ix.Fields = sortParts(ix.parts)
		m.def.Indexes = append(m.def.Indexes, ix.Index)
	}
	for _, f := range m.def.Fields {
		if f.Ref != "" && m.def.Key[0].Name != f.Name &&
			!slices.ContainsFunc(m.def.Indexes, func(ix Index) bool { return ix.Fields[0].Name == f.Name && !ix.Fields[0].Text }) {
			return nil, fmt.Errorf("%w: %v: field %q has ref and needs an index without text: add index to it", ErrSchema, typ, f.Name)
		}
	}
	return m, nil
}

// sortParts sorts the fields of a key by the given position. Those without one
// (0) keep the order of the struct and go first.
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

// parseOption reads name[=arg][:position][:desc][:text], ref=table[:cascade]
// or was=name.
func parseOption(s string) (option, error) {
	if old, ok := strings.CutPrefix(s, "was="); ok && old != "" {
		return option{name: "was", arg: old}, nil // a name can have any character
	}
	parts := strings.Split(s, ":")
	var o option
	var hasArg bool
	o.name, o.arg, hasArg = strings.Cut(parts[0], "=")
	isIndex := o.name == "index" || o.name == "unique"
	switch {
	case o.name == "ref":
		o.cascade = len(parts) == 2 && parts[1] == "cascade"
		if o.arg == "" || len(parts) > 1 && !o.cascade {
			return o, fmt.Errorf("malformed option %q: it must be ref=table or ref=table:cascade", s)
		}
		return o, nil
	case o.name == "was":
		return o, fmt.Errorf("malformed option %q: it must be was=name", s)
	case !isIndex && !slices.Contains([]string{"key", "serial", "json"}, o.name):
		return o, fmt.Errorf("unknown option %q", s)
	case hasArg && (!isIndex || o.arg == ""), len(parts) > 1 && !isIndex && o.name != "key":
		return o, fmt.Errorf("malformed option %q", s)
	}
	for _, p := range parts[1:] {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && o.pos == 0 {
			o.pos = n
		} else if p == "desc" && !o.desc {
			o.desc = true
		} else if p == "text" && !o.text && isIndex {
			o.text = true
		} else {
			return o, fmt.Errorf("malformed option %q", s)
		}
	}
	return o, nil
}

// elem returns what t points to, if it is a pointer.
func elem(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// kindOf returns the field type that corresponds to a Go type, or 0.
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

// toValue converts a Go value to the one that is stored. It returns false if
// the type is not supported.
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
			return nil, fmt.Errorf("%w: field %q: %w", ErrBadRow, f.name, err)
		}
		return string(b), nil
	}
	x, _ := toValue(v) // newModel has already checked the type
	return x, nil
}

// decode puts a value read from the table into dst.
func (f *modelField) decode(dst reflect.Value, v any) error {
	fail := func(why string) error {
		return fmt.Errorf("%w: field %q is %v and the table has %T: %s", ErrSchema, f.name, f.typ, v, why)
	}
	if f.json {
		s, ok := v.(string)
		if !ok {
			return fail("it is not json")
		}
		if err := json.Unmarshal([]byte(s), dst.Addr().Interface()); err != nil {
			return fail(err.Error())
		}
		return nil
	}
	if dst.Kind() == reflect.Pointer {
		if v == nil {
			return nil // it is already nil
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
			fits = !dst.OverflowFloat(x)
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
		return fail("the type does not match")
	}
	if !fits {
		return fail("the value does not fit")
	}
	return nil
}

// prefixOf is the last value of Query.Prefix.
type prefixOf struct{ v any }

// arg converts a search value to the type of the field. Numbers can be given in
// any integer type as long as the value fits, so that Get(1) also works with a
// uint or float field.
func arg(v any, kind Kind) (any, error) {
	if p, ok := v.(Prefix); ok {
		v = prefixOf{string(p)}
	}
	if p, ok := v.(prefixOf); ok {
		x, _ := toValue(reflect.ValueOf(p.v))
		s, ok := x.(string)
		if !ok {
			return nil, fmt.Errorf("%w: Prefix needs a string, not a %T", ErrKeyType, p.v)
		}
		return Prefix(s), nil
	}
	x, ok := toValue(reflect.ValueOf(v))
	if !ok {
		return nil, fmt.Errorf("%w: cannot search for a %T value", ErrKeyType, v)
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

// args converts the search values of an index ("" = primary key).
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

// sync creates the table or brings it into line with the struct.
func (m *model) sync(tx *Tx) error {
	if err := tx.mustHave(m); err != nil {
		return err
	}
	if err := m.syncTable(tx); err != nil {
		return err
	}
	return m.syncRefs(tx)
}

// syncRefs adds the missing references. It is separate because, when several
// tables are opened at once, they must all exist first.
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

// rename gives their current name to the fields that the table still has under
// a previous one (was=name), and to the indexes that are called like them. If
// the table already has the current name, it changes nothing: the tag can stay
// there forever.
func (m *model) rename(t *Table) error {
	for _, f := range m.fields {
		names := t.Columns()
		if slices.Contains(names, f.name) {
			continue
		}
		i := slices.IndexFunc(f.was, func(old string) bool { return slices.Contains(names, old) })
		if i < 0 {
			continue
		}
		old := f.was[i]
		if err := t.RenameField(old, f.name); err != nil {
			return err
		}
		d, err := t.Def()
		if err != nil {
			return err
		}
		has := func(ixs []Index, name string) bool {
			return slices.ContainsFunc(ixs, func(ix Index) bool { return ix.Name == name })
		}
		if has(d.Indexes, old) && !has(d.Indexes, f.name) && !has(m.def.Indexes, old) && has(m.def.Indexes, f.name) {
			if err := t.RenameIndex(old, f.name); err != nil {
				return err
			}
		}
	}
	return nil
}

// syncTable does everything except new references.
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
	if err := m.rename(t); err != nil {
		return err
	}
	have, err := t.Def()
	if err != nil {
		return err
	}
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%w: table %q does not match %v: %s", ErrSchema, m.def.Name, m.typ, fmt.Sprintf(format, args...))
	}
	if !slices.Equal(have.Key, m.def.Key) {
		return fail("the primary key is different")
	}
	for i, f := range m.def.Fields {
		ref, cascade := f.Ref, f.Cascade
		f.Ref, f.Cascade = "", false // syncRefs does it
		at := slices.IndexFunc(have.Fields, func(h Field) bool { return h.Name == f.Name })
		if at < 0 {
			if f.Serial {
				return fail("serial field %q cannot be added to a table that already exists", f.Name)
			}
			if !f.Nullable {
				// The records that are already there take the Go zero value.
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
			return fail("field %q is %v and in the table it is %v", f.Name, f.Kind, h.Kind)
		case h.Nullable != f.Nullable:
			return fail("field %q does not match in whether it allows NULL (pointer)", f.Name)
		case h.Serial != f.Serial:
			return fail("field %q does not match in whether it is serial", f.Name)
		case h.Ref != "" && (h.Ref != ref || h.Cascade != cascade):
			if err := t.DropRef(f.Name); err != nil {
				return err
			}
			have.Fields[at].Ref = ""
		}
		// Files from before Field.Time do not have it. As it only informs, with
		// ReadOnly it is no reason to refuse the table.
		if have.Fields[at].Time != f.Time && !tx.db.readOnly {
			if err := t.SetTime(f.Name, f.Time); err != nil {
				return err
			}
		}
	}
	// If a previous name is still there, an older program has created the field
	// again. Its data is kept, but without ref or indexes: as this struct always
	// leaves it empty, a unique index would not let it insert anything.
	for i, h := range have.Fields {
		if m.previous[h.Name] && h.Ref != "" {
			if err := t.DropRef(h.Name); err != nil {
				return err
			}
			have.Fields[i].Ref = ""
		}
	}
	// Extra indexes are dropped, unless they are on fields that this struct does
	// not know.
	for _, h := range have.Indexes {
		known := !slices.ContainsFunc(h.Fields, func(k KeyField) bool {
			_, ok := m.byName[k.Name]
			return !ok && !m.previous[k.Name]
		})
		same := slices.ContainsFunc(m.def.Indexes, func(ix Index) bool { return equalIndex(ix, h) })
		replaced := slices.ContainsFunc(m.def.Indexes, func(ix Index) bool { return ix.Name == h.Name })
		if !same && (known || replaced) {
			// If the first field has a reference, it may need this index. syncRefs will set
			// it again.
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
