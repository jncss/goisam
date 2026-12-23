package table

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jncss/goisam/internal/keyenc"
	"github.com/jncss/goisam/internal/pager"
	"github.com/jncss/goisam/internal/record"
)

// MaxName is the maximum length, in bytes, of a name.
const MaxName = 64

// Field is a field of a table.
type Field struct {
	Name     string
	Kind     keyenc.Kind
	Nullable bool

	// Default is the value that existing records take when the field is added with
	// AddField. In Insert, all the values must always be given.
	Default any

	// Serial makes the field auto-increment: when nil is inserted in it, it takes
	// the value after the last one used (the first is 1). A value can also be
	// given; if it is greater than the last one, the numbering goes on from there.
	// It must be Int64, without Nullable or Default, there can be one per table and
	// it can only be defined when creating it.
	Serial bool

	// Ref is the name of a table, which can be the same one. The field refers to
	// it: the value must be the primary key of one of its records, or NULL.
	// Otherwise, saving it gives ErrNoRef; and deleting a record that is referred
	// to gives ErrInUse. The primary key of that table must have a single field, of
	// the same type, and the primary key or an index of this one must begin with
	// the field.
	Ref string

	// Cascade makes deleting the record that Ref refers to also delete the one that
	// has this field, instead of giving ErrInUse.
	Cascade bool

	// Time tells that an Int64 field is a date: microseconds since 1970, in UTC.
	// It is only information for whoever shows the data or writes a struct for it:
	// the values are still int64. Store sets it for the time.Time fields. See
	// SetTime.
	Time bool
}

// KeyField is a field of a key, either primary or of an index.
type KeyField struct {
	Name string
	Desc bool

	// Text makes the index ignore case and accents in a String field: it sorts and
	// searches it simplified with keyenc.Fold. If it is Unique, "Anna" and "ANNA"
	// are duplicates. The record keeps the original string, but Cursor.Key gives
	// the simplified one. It cannot be in the primary key.
	Text bool
}

// Index describes a secondary index. With Unique there cannot be two records
// with the same values, unless one of them is NULL.
type Index struct {
	Name   string
	Fields []KeyField
	Unique bool
}

// Def describes a table.
type Def struct {
	Name    string
	Fields  []Field
	Key     []KeyField // primary key: mandatory, unique and without NULL
	Indexes []Index
}

// tableMeta is the definition as it is stored (in JSON) in the catalog. Fields
// are never removed from Fields: that way records of any version can be read. A
// field is in the versions v with Added <= v and (Dropped = 0 or v < Dropped).
type tableMeta struct {
	Name    string
	Version uint16
	Fields  []fieldMeta
	Key     []partMeta
	Root    pager.PageID
	Indexes []indexMeta
	Serial  int64 `json:",omitempty"` // last value of the Serial field
}

type fieldMeta struct {
	Name     string
	Kind     keyenc.Kind
	Nullable bool   `json:",omitempty"`
	Serial   bool   `json:",omitempty"`
	Ref      string `json:",omitempty"`
	Cascade  bool   `json:",omitempty"`
	Time     bool   `json:",omitempty"`
	Default  []byte `json:",omitempty"` // record of a single field, version 0
	Added    uint16
	Dropped  uint16 `json:",omitempty"`
}

// partMeta is a field of a key; Field is the position in tableMeta.Fields.
type partMeta struct {
	Field int
	Desc  bool `json:",omitempty"`
	Text  bool `json:",omitempty"`
}

type indexMeta struct {
	Name   string
	Unique bool `json:",omitempty"`
	Parts  []partMeta
	Root   pager.PageID
}

func (f fieldMeta) inVersion(v uint16) bool {
	return f.Added <= v && (f.Dropped == 0 || v < f.Dropped)
}

func (f fieldMeta) defaultLayout() *record.Layout {
	return record.NewLayout(0, []record.Type{{Name: f.Name, Kind: f.Kind, Nullable: true}})
}

func (f fieldMeta) defaultValue() (any, error) {
	if f.Default == nil {
		return nil, nil
	}
	return f.defaultLayout().Get(f.Default, 0)
}

func newFieldMeta(f Field, version uint16) (fieldMeta, error) {
	m := fieldMeta{Name: f.Name, Kind: f.Kind, Nullable: f.Nullable, Serial: f.Serial, Ref: f.Ref, Cascade: f.Cascade, Time: f.Time, Added: version}
	if f.Default == nil {
		return m, nil
	}
	if f.Kind < keyenc.Int64 || f.Kind > keyenc.Bool {
		return m, fmt.Errorf("unknown type in field %q", f.Name)
	}
	var err error
	m.Default, err = m.defaultLayout().Append(nil, []any{f.Default})
	return m, err
}

// newMeta converts a public definition. It does not validate it completely.
func newMeta(d Def) (tableMeta, error) {
	m := tableMeta{Name: d.Name, Version: 1}
	for _, f := range d.Fields {
		fm, err := newFieldMeta(f, 1)
		if err != nil {
			return m, err
		}
		m.Fields = append(m.Fields, fm)
	}
	var err error
	if m.Key, err = m.parts(d.Key); err != nil {
		return m, err
	}
	for _, ix := range d.Indexes {
		im, err := m.newIndex(ix)
		if err != nil {
			return m, err
		}
		m.Indexes = append(m.Indexes, im)
	}
	return m, nil
}

func (m *tableMeta) newIndex(ix Index) (indexMeta, error) {
	parts, err := m.parts(ix.Fields)
	return indexMeta{Name: ix.Name, Unique: ix.Unique, Parts: parts}, err
}

func (m *tableMeta) parts(key []KeyField) ([]partMeta, error) {
	var out []partMeta
	for _, k := range key {
		i := m.field(k.Name)
		if i < 0 {
			return nil, fmt.Errorf("there is no field %q", k.Name)
		}
		out = append(out, partMeta{i, k.Desc, k.Text})
	}
	return out, nil
}

// field returns the position of the live field with this name, or -1.
func (m *tableMeta) field(name string) int {
	return slices.IndexFunc(m.Fields, func(f fieldMeta) bool { return f.Dropped == 0 && f.Name == name })
}

// clone makes a copy that can be modified without touching the original.
func (m tableMeta) clone() tableMeta {
	m.Fields = slices.Clone(m.Fields)
	m.Indexes = slices.Clone(m.Indexes)
	return m
}

func checkName(what, name string) error {
	if name == "" || len(name) > MaxName || !utf8.ValidString(name) || strings.ContainsRune(name, 0) {
		return fmt.Errorf("invalid %s name: %q", what, name)
	}
	return nil
}

// validate checks the whole definition, whether it comes from the caller or
// from disk.
func (m *tableMeta) validate() error {
	if err := checkName("table", m.Name); err != nil {
		return err
	}
	if m.Version == 0 {
		return fmt.Errorf("version 0")
	}
	if m.Serial < 0 {
		return fmt.Errorf("negative Serial counter")
	}
	serial := false
	names := map[string]bool{}
	for _, f := range m.Fields {
		if err := checkName("field", f.Name); err != nil {
			return err
		}
		if f.Kind < keyenc.Int64 || f.Kind > keyenc.Bool {
			return fmt.Errorf("unknown type in field %q", f.Name)
		}
		if f.Added == 0 || f.Added > m.Version || f.Dropped > m.Version || f.Dropped != 0 && f.Dropped <= f.Added {
			return fmt.Errorf("inconsistent versions in field %q", f.Name)
		}
		if f.Time && (f.Kind != keyenc.Int64 || f.Serial) {
			return fmt.Errorf("field %q has Time: it must be int64, and not Serial", f.Name)
		}
		if f.Serial {
			if f.Kind != keyenc.Int64 || f.Nullable || f.Default != nil || f.Added != 1 {
				return fmt.Errorf("Serial field %q must be int64, without Nullable or Default, and can only be defined when creating the table", f.Name)
			}
			if serial {
				return fmt.Errorf("there is more than one Serial field")
			}
			serial = true
		}
		def, err := f.defaultValue()
		if err != nil {
			return err
		}
		if def == nil && !f.Nullable && f.Added > 1 {
			return fmt.Errorf("field %q is added to existing records: it must have a Default or be Nullable", f.Name)
		}
		if f.Dropped != 0 {
			continue
		}
		if names[f.Name] {
			return fmt.Errorf("repeated field %q", f.Name)
		}
		names[f.Name] = true
	}
	if err := m.validateParts("the primary key", m.Key); err != nil {
		return err
	}
	for _, p := range m.Key {
		if f := m.Fields[p.Field]; f.Nullable {
			return fmt.Errorf("field %q is in the primary key and cannot be Nullable", f.Name)
		}
		if p.Text {
			return fmt.Errorf("field %q is in the primary key and cannot be Text", m.Fields[p.Field].Name)
		}
	}
	names = map[string]bool{}
	for _, ix := range m.Indexes {
		if err := checkName("index", ix.Name); err != nil {
			return err
		}
		if names[ix.Name] {
			return fmt.Errorf("repeated index %q", ix.Name)
		}
		names[ix.Name] = true
		if err := m.validateParts(fmt.Sprintf("index %q", ix.Name), ix.Parts); err != nil {
			return err
		}
	}
	for i, f := range m.Fields {
		if f.Cascade && f.Ref == "" {
			return fmt.Errorf("field %q has Cascade without Ref", f.Name)
		}
		if f.Ref == "" || f.Dropped != 0 {
			continue
		}
		if err := checkName("table", f.Ref); err != nil {
			return err
		}
		if !m.leads(i) {
			return fmt.Errorf("field %q refers to %q: an index that begins with this field is needed", f.Name, f.Ref)
		}
	}
	return nil
}

func (m *tableMeta) validateParts(what string, parts []partMeta) error {
	if len(parts) == 0 {
		return fmt.Errorf("%s has no fields", what)
	}
	seen := map[int]bool{}
	for _, p := range parts {
		if p.Field < 0 || p.Field >= len(m.Fields) || m.Fields[p.Field].Dropped != 0 {
			return fmt.Errorf("%s uses a field that does not exist", what)
		}
		if seen[p.Field] {
			return fmt.Errorf("%s repeats field %q", what, m.Fields[p.Field].Name)
		}
		seen[p.Field] = true
		if f := m.Fields[p.Field]; p.Text && f.Kind != keyenc.String {
			return fmt.Errorf("%s: field %q is %v and cannot be Text", what, f.Name, f.Kind)
		}
	}
	return nil
}

func (m *tableMeta) nextVersion() error {
	if m.Version == math.MaxUint16 {
		return fmt.Errorf("%w: table %q has used up its schema versions", ErrSchema, m.Name)
	}
	m.Version++
	return nil
}

func (m *tableMeta) marshal() ([]byte, error) { return json.Marshal(m) }

func unmarshalMeta(b []byte) (tableMeta, error) {
	var m tableMeta
	err := json.Unmarshal(b, &m)
	if err == nil {
		err = m.validate()
	}
	if err != nil {
		return m, fmt.Errorf("%w: definition of a table: %v", ErrCorrupt, err)
	}
	return m, nil
}

// def rebuilds the public definition of the current schema.
func (m *tableMeta) def() (Def, error) {
	d := Def{Name: m.Name}
	for _, f := range m.Fields {
		if f.Dropped != 0 {
			continue
		}
		v, err := f.defaultValue()
		if err != nil {
			return d, err
		}
		d.Fields = append(d.Fields, Field{Name: f.Name, Kind: f.Kind, Nullable: f.Nullable, Default: v, Serial: f.Serial, Ref: f.Ref, Cascade: f.Cascade, Time: f.Time})
	}
	key := func(parts []partMeta) (out []KeyField) {
		for _, p := range parts {
			out = append(out, KeyField{m.Fields[p.Field].Name, p.Desc, p.Text})
		}
		return out
	}
	d.Key = key(m.Key)
	for _, ix := range m.Indexes {
		d.Indexes = append(d.Indexes, Index{ix.Name, key(ix.Parts), ix.Unique})
	}
	return d, nil
}
