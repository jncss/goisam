package table

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jncss/goisam/keyenc"
	"github.com/jncss/goisam/pager"
	"github.com/jncss/goisam/record"
)

// MaxName és la longitud màxima, en bytes, d'un nom.
const MaxName = 64

// Field és un camp d'una taula.
type Field struct {
	Name     string
	Kind     keyenc.Kind
	Nullable bool

	// Default és el valor que prenen els registres ja existents quan el camp
	// s'afegeix amb AddField. A Insert s'han de donar sempre tots els valors.
	Default any

	// Serial fa que el camp sigui autoincremental: en inserir-hi nil pren el
	// valor següent a l'últim fet servir (el primer és 1). També s'hi pot donar
	// un valor; si és més gran que l'últim, la numeració continua des d'allà.
	// Ha de ser Int64, sense Nullable ni Default, n'hi pot haver un per taula i
	// només es pot definir en crear-la.
	Serial bool

	// Ref és el nom d'una taula, que pot ser la mateixa. El camp hi fa referència:
	// el valor ha de ser la clau primària d'un dels seus registres, o NULL. Si no,
	// en desar-lo hi ha ErrNoRef; i esborrar un registre a què se'n fa referència
	// dona ErrInUse. La clau primària d'aquella taula ha de tenir un sol camp, del
	// mateix tipus, i la primària o un índex d'aquesta ha de començar pel camp.
	Ref string

	// Cascade fa que, en esborrar el registre a què fa referència Ref, s'esborri
	// també el que té aquest camp, en lloc d'haver-hi ErrInUse.
	Cascade bool
}

// KeyField és un camp d'una clau, primària o d'índex.
type KeyField struct {
	Name string
	Desc bool

	// Text fa que l'índex no distingeixi majúscules ni accents d'un camp String:
	// l'ordena i el cerca simplificat amb keyenc.Fold. Si és Unique, "Anna" i
	// "ANNA" són repetits. El registre conserva el text original, però
	// Cursor.Key dona el simplificat. No pot ser a la clau primària.
	Text bool
}

// Index descriu un índex secundari. En un de Unique no hi pot haver dos
// registres amb els mateixos valors, tret que algun sigui NULL.
type Index struct {
	Name   string
	Fields []KeyField
	Unique bool
}

// Def descriu una taula.
type Def struct {
	Name    string
	Fields  []Field
	Key     []KeyField // clau primària: obligatòria, única i sense NULL
	Indexes []Index
}

// tableMeta és la definició tal com es desa (en JSON) al catàleg. Els camps no
// es treuen mai de Fields: així es poden llegir registres de qualsevol versió.
// Un camp és a les versions v amb Added <= v i (Dropped = 0 o v < Dropped).
type tableMeta struct {
	Name    string
	Version uint16
	Fields  []fieldMeta
	Key     []partMeta
	Root    pager.PageID
	Indexes []indexMeta
	Serial  int64 `json:",omitempty"` // últim valor del camp Serial
}

type fieldMeta struct {
	Name     string
	Kind     keyenc.Kind
	Nullable bool   `json:",omitempty"`
	Serial   bool   `json:",omitempty"`
	Ref      string `json:",omitempty"`
	Cascade  bool   `json:",omitempty"`
	Default  []byte `json:",omitempty"` // registre d'un sol camp, versió 0
	Added    uint16
	Dropped  uint16 `json:",omitempty"`
}

// partMeta és un camp d'una clau; Field és la posició a tableMeta.Fields.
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
	m := fieldMeta{Name: f.Name, Kind: f.Kind, Nullable: f.Nullable, Serial: f.Serial, Ref: f.Ref, Cascade: f.Cascade, Added: version}
	if f.Default == nil {
		return m, nil
	}
	if f.Kind < keyenc.Int64 || f.Kind > keyenc.Bool {
		return m, fmt.Errorf("tipus desconegut al camp %q", f.Name)
	}
	var err error
	m.Default, err = m.defaultLayout().Append(nil, []any{f.Default})
	return m, err
}

// newMeta converteix una definició pública. No la valida del tot.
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
			return nil, fmt.Errorf("no hi ha cap camp %q", k.Name)
		}
		out = append(out, partMeta{i, k.Desc, k.Text})
	}
	return out, nil
}

// field retorna la posició del camp viu amb aquest nom, o -1.
func (m *tableMeta) field(name string) int {
	return slices.IndexFunc(m.Fields, func(f fieldMeta) bool { return f.Dropped == 0 && f.Name == name })
}

// clone fa una còpia que es pot modificar sense tocar l'original.
func (m tableMeta) clone() tableMeta {
	m.Fields = slices.Clone(m.Fields)
	m.Indexes = slices.Clone(m.Indexes)
	return m
}

func checkName(what, name string) error {
	if name == "" || len(name) > MaxName || !utf8.ValidString(name) || strings.ContainsRune(name, 0) {
		return fmt.Errorf("nom de %s incorrecte: %q", what, name)
	}
	return nil
}

// validate comprova tota la definició, tant si ve del cridant com del disc.
func (m *tableMeta) validate() error {
	if err := checkName("taula", m.Name); err != nil {
		return err
	}
	if m.Version == 0 {
		return fmt.Errorf("versió 0")
	}
	if m.Serial < 0 {
		return fmt.Errorf("comptador Serial negatiu")
	}
	serial := false
	names := map[string]bool{}
	for _, f := range m.Fields {
		if err := checkName("camp", f.Name); err != nil {
			return err
		}
		if f.Kind < keyenc.Int64 || f.Kind > keyenc.Bool {
			return fmt.Errorf("tipus desconegut al camp %q", f.Name)
		}
		if f.Added == 0 || f.Added > m.Version || f.Dropped > m.Version || f.Dropped != 0 && f.Dropped <= f.Added {
			return fmt.Errorf("versions incoherents al camp %q", f.Name)
		}
		if f.Serial {
			if f.Kind != keyenc.Int64 || f.Nullable || f.Default != nil || f.Added != 1 {
				return fmt.Errorf("el camp Serial %q ha de ser int64, sense Nullable ni Default, i només es pot definir en crear la taula", f.Name)
			}
			if serial {
				return fmt.Errorf("hi ha més d'un camp Serial")
			}
			serial = true
		}
		def, err := f.defaultValue()
		if err != nil {
			return err
		}
		if def == nil && !f.Nullable && f.Added > 1 {
			return fmt.Errorf("el camp %q s'afegeix a registres existents: ha de tenir Default o ser Nullable", f.Name)
		}
		if f.Dropped != 0 {
			continue
		}
		if names[f.Name] {
			return fmt.Errorf("camp %q repetit", f.Name)
		}
		names[f.Name] = true
	}
	if err := m.validateParts("la clau primària", m.Key); err != nil {
		return err
	}
	for _, p := range m.Key {
		if f := m.Fields[p.Field]; f.Nullable {
			return fmt.Errorf("el camp %q és de la clau primària i no pot ser Nullable", f.Name)
		}
		if p.Text {
			return fmt.Errorf("el camp %q és de la clau primària i no pot ser Text", m.Fields[p.Field].Name)
		}
	}
	names = map[string]bool{}
	for _, ix := range m.Indexes {
		if err := checkName("índex", ix.Name); err != nil {
			return err
		}
		if names[ix.Name] {
			return fmt.Errorf("índex %q repetit", ix.Name)
		}
		names[ix.Name] = true
		if err := m.validateParts(fmt.Sprintf("l'índex %q", ix.Name), ix.Parts); err != nil {
			return err
		}
	}
	for i, f := range m.Fields {
		if f.Cascade && f.Ref == "" {
			return fmt.Errorf("el camp %q té Cascade sense Ref", f.Name)
		}
		if f.Ref == "" || f.Dropped != 0 {
			continue
		}
		if err := checkName("taula", f.Ref); err != nil {
			return err
		}
		if !m.leads(i) {
			return fmt.Errorf("el camp %q fa referència a %q: cal un índex que comenci per aquest camp", f.Name, f.Ref)
		}
	}
	return nil
}

func (m *tableMeta) validateParts(what string, parts []partMeta) error {
	if len(parts) == 0 {
		return fmt.Errorf("%s no té cap camp", what)
	}
	seen := map[int]bool{}
	for _, p := range parts {
		if p.Field < 0 || p.Field >= len(m.Fields) || m.Fields[p.Field].Dropped != 0 {
			return fmt.Errorf("%s fa servir un camp que no existeix", what)
		}
		if seen[p.Field] {
			return fmt.Errorf("%s repeteix el camp %q", what, m.Fields[p.Field].Name)
		}
		seen[p.Field] = true
		if f := m.Fields[p.Field]; p.Text && f.Kind != keyenc.String {
			return fmt.Errorf("%s: el camp %q és %v i no pot ser Text", what, f.Name, f.Kind)
		}
	}
	return nil
}

func (m *tableMeta) nextVersion() error {
	if m.Version == math.MaxUint16 {
		return fmt.Errorf("%w: la taula %q ha exhaurit les versions d'esquema", ErrSchema, m.Name)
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
		return m, fmt.Errorf("%w: definició d'una taula: %v", ErrCorrupt, err)
	}
	return m, nil
}

// def reconstrueix la definició pública de l'esquema actual.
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
		d.Fields = append(d.Fields, Field{Name: f.Name, Kind: f.Kind, Nullable: f.Nullable, Default: v, Serial: f.Serial, Ref: f.Ref, Cascade: f.Cascade})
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
