package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"slices"
	"unicode/utf8"

	"github.com/jncss/goisam"
	"github.com/jncss/goisam/internal/pager"
)

// loadBatch is roughly how many bytes of input are loaded in each transaction
// when the file is new: the new pages are in memory until the commit.
var loadBatch = 16 << 20

// load loads what dump writes. If the file does not exist, it creates it; as it
// then makes several transactions, it fills it under another name and only
// renames it when it is complete. If it already exists, it does everything in a
// single one: either everything gets in or nothing does.
func load(path string, in io.Reader, out io.Writer) (err error) {
	l := &loader{in: bufio.NewReader(in), limit: math.MaxInt}
	target := path
	_, err = os.Stat(path)
	isNew := errors.Is(err, os.ErrNotExist)
	if err != nil && !isNew {
		return err
	}
	if isNew {
		target += ".tmp"
		l.limit = loadBatch
		if _, err := os.Lstat(target); err == nil {
			return fmt.Errorf("%s already exists: another load is running, or one was left halfway", target)
		}
	}
	var db *goisam.DB
	if isNew {
		db, err = goisam.Open(target, nil)
	} else {
		db, err = open(target, false)
	}
	if err != nil {
		return err
	}
	for err == nil && !l.eof {
		err = db.Update(l.batch)
	}
	if err == nil && l.tables == 0 {
		err = errors.New("the input has no tables")
	}
	if e := db.Close(); err == nil {
		err = e
	}
	if isNew {
		if err == nil {
			err = os.Rename(target, path)
		}
		if err != nil {
			os.Remove(target)
		} else {
			pager.SyncDir(path)
		}
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "ok: %s, %s\n", plural(l.tables, "table", "tables"), plural(l.rows, "record", "records"))
	return nil
}

type loader struct {
	in    *bufio.Reader
	limit int
	eof   bool
	line  int

	name   string // current table
	fields []goisam.Field

	// refs are the tables with references, which are set at the end: the table they
	// refer to, or the record, can come later.
	refs map[string][]goisam.Field

	tables, rows int
}

// batch reads lines until there are none left or the limit is passed.
func (l *loader) batch(tx *goisam.Tx) error {
	var t *goisam.Table
	if l.name != "" {
		var err error
		if t, err = tx.Table(l.name); err != nil {
			return err
		}
	}
	for n := 0; n < l.limit; {
		line, err := l.in.ReadBytes('\n')
		if err == io.EOF {
			l.eof = true
		} else if err != nil {
			return err
		}
		l.line++
		n += len(line)
		if line = bytes.TrimSpace(line); len(line) > 0 {
			if t, err = l.load(tx, t, line); err != nil {
				return fmt.Errorf("line %d: %w", l.line, err)
			}
		}
		if l.eof {
			return l.addRefs(tx)
		}
	}
	return nil
}

// addRefs sets the references, and checks that all the records comply with
// them.
func (l *loader) addRefs(tx *goisam.Tx) error {
	for _, name := range slices.Sorted(maps.Keys(l.refs)) {
		t, err := tx.Table(name)
		if err != nil {
			return err
		}
		for _, f := range l.refs[name] {
			if err := t.AddRef(f.Name, f.Ref, f.Cascade); err != nil {
				return err
			}
		}
	}
	return nil
}

// load processes a line and returns the table where the next records go.
func (l *loader) load(tx *goisam.Tx, t *goisam.Table, line []byte) (*goisam.Table, error) {
	obj, err := parseObject(line)
	if err != nil {
		return nil, err
	}
	if isHeader(obj) {
		return l.startTable(tx, line)
	}
	if t == nil {
		return nil, errors.New(`the line {"table": ..., "definition": ...} must come before the first record`)
	}
	row := make([]any, len(l.fields))
	for i, f := range l.fields {
		raw, ok := obj[f.Name]
		if !ok && !f.Nullable && !f.Serial {
			return nil, fmt.Errorf("field %q is missing", f.Name)
		}
		delete(obj, f.Name)
		if !ok {
			continue // NULL, or the next serial
		}
		if row[i], err = parseValue(f.Kind, raw); err != nil {
			return nil, fmt.Errorf("field %q: %w", f.Name, err)
		}
	}
	for name := range obj {
		return nil, fmt.Errorf("table %q has no field %q", l.name, name)
	}
	l.rows++
	return t, t.Insert(row...)
}

// isHeader tells the header apart from a record with fields of the same names:
// the value of a field is never an object with "fields".
func isHeader(obj map[string]json.RawMessage) bool {
	if obj["table"] == nil || len(obj["definition"]) == 0 || obj["definition"][0] != '{' {
		return false
	}
	def, err := parseObject(obj["definition"])
	return err == nil && def["fields"] != nil
}

// startTable creates the table or, if it is already there, checks that it is
// the same.
func (l *loader) startTable(tx *goisam.Tx, line []byte) (*goisam.Table, error) {
	var h jsonHeader
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&h); err != nil {
		return nil, err
	}
	d, err := h.def()
	if err != nil {
		return nil, err
	}
	t, err := tx.Table(d.Name)
	if errors.Is(err, goisam.ErrNoTable) {
		t, err = tx.CreateTable(withoutRefs(d))
	} else if err == nil {
		err = l.adopt(t, d)
	}
	if err != nil {
		return nil, err
	}
	for _, f := range d.Fields {
		if f.Ref != "" && l.refs[d.Name] == nil {
			if l.refs == nil {
				l.refs = map[string][]goisam.Field{}
			}
			l.refs[d.Name] = slices.DeleteFunc(slices.Clone(d.Fields), func(f goisam.Field) bool { return f.Ref == "" })
		}
	}
	if h.LastSerial != 0 {
		if err := t.AdvanceSerial(h.LastSerial); err != nil {
			return nil, err
		}
	}
	l.name, l.fields = d.Name, d.Fields
	l.tables++
	return t, nil
}

func withoutRefs(d goisam.Def) goisam.Def {
	d.Fields = slices.Clone(d.Fields)
	for i := range d.Fields {
		d.Fields[i].Ref, d.Fields[i].Cascade = "", false
	}
	return d
}

// adopt checks that a table that already exists is like d, and removes its
// references until the end.
func (l *loader) adopt(t *goisam.Table, d goisam.Def) error {
	old, err := t.Def()
	if err != nil {
		return err
	}
	if l.refs[d.Name] != nil { // it had already come up: it does not have them
		old, d = withoutRefs(old), withoutRefs(d)
	}
	// They are compared as JSON because NaN is not equal to itself.
	a, err := json.Marshal(newHeader(old))
	if err != nil {
		return err
	}
	b, err := json.Marshal(newHeader(d))
	if err == nil && !bytes.Equal(a, b) {
		err = fmt.Errorf("table %q already exists with a different definition", d.Name)
	}
	if err != nil {
		return err
	}
	for _, f := range old.Fields {
		if f.Ref != "" {
			if err := t.DropRef(f.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *jsonHeader) def() (goisam.Def, error) {
	keys := func(in []jsonKey) (out []goisam.KeyField) {
		for _, k := range in {
			out = append(out, goisam.KeyField{Name: k.Field, Desc: k.Desc, Text: k.Text})
		}
		return out
	}
	d := goisam.Def{Name: h.Table, Key: keys(h.Definition.Key)}
	for _, c := range h.Definition.Fields {
		f := goisam.Field{Name: c.Name, Nullable: c.Nullable, Serial: c.Serial, Ref: c.Ref, Cascade: c.Cascade}
		i := slices.IndexFunc(kinds, func(k goisam.Kind) bool { return k.String() == c.Type })
		if i < 0 {
			return d, fmt.Errorf("field %q: unknown type %q", c.Name, c.Type)
		}
		f.Kind = kinds[i]
		if c.Default != nil {
			raw, err := json.Marshal(c.Default)
			if err == nil {
				f.Default, err = parseValue(f.Kind, raw)
			}
			if err != nil {
				return d, fmt.Errorf("field %q: default: %w", c.Name, err)
			}
		}
		d.Fields = append(d.Fields, f)
	}
	for _, ix := range h.Definition.Indexes {
		d.Indexes = append(d.Indexes, goisam.Index{Name: ix.Name, Fields: keys(ix.Fields), Unique: ix.Unique})
	}
	return d, nil
}

var kinds = []goisam.Kind{goisam.Int64, goisam.Uint64, goisam.Float64, goisam.String, goisam.Bytes, goisam.Bool}

// parseObject reads a single object. Unlike json.Unmarshal, it rejects repeated
// keys and text that is not UTF-8, which would silently lose data.
func parseObject(b []byte) (map[string]json.RawMessage, error) {
	if !utf8.Valid(b) {
		return nil, errors.New("the text is not UTF-8")
	}
	if !json.Valid(b) {
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			return nil, fmt.Errorf("invalid JSON: %w", err)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("a JSON object was expected")
	}
	obj := make(map[string]json.RawMessage)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key := tok.(string) // the JSON is valid: there is always a key here
		if _, dup := obj[key]; dup {
			return nil, fmt.Errorf("field %q is repeated", key)
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		obj[key] = raw
	}
	return obj, nil
}

// parseValue is the inverse of jsonValue.
func parseValue(k goisam.Kind, raw json.RawMessage) (any, error) {
	if string(raw) == "null" {
		return nil, nil
	}
	bad := func() (any, error) { return nil, fmt.Errorf("%.40s is not a valid %v", raw, k) }
	var s string
	isString := json.Unmarshal(raw, &s) == nil
	switch k {
	case goisam.Int64:
		var v int64
		if json.Unmarshal(raw, &v) != nil {
			return bad()
		}
		return v, nil
	case goisam.Uint64:
		var v uint64
		if json.Unmarshal(raw, &v) != nil {
			return bad()
		}
		return v, nil
	case goisam.Bool:
		var v bool
		if json.Unmarshal(raw, &v) != nil {
			return bad()
		}
		return v, nil
	case goisam.Float64:
		switch {
		case isString && s == "NaN":
			return math.NaN(), nil
		case isString && s == "+Inf":
			return math.Inf(1), nil
		case isString && s == "-Inf":
			return math.Inf(-1), nil
		}
		var v float64
		if json.Unmarshal(raw, &v) != nil {
			return bad()
		}
		return v, nil
	case goisam.Bytes:
		if !isString {
			return bad()
		}
		v, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("invalid base64: %w", err)
		}
		return v, nil
	case goisam.String:
		if isString {
			return s, nil
		}
		obj, err := parseObject(raw)
		if err != nil || len(obj) != 1 || obj["base64"] == nil {
			return bad()
		}
		v, err := parseValue(goisam.Bytes, obj["base64"])
		if b, ok := v.([]byte); ok {
			return string(b), nil
		}
		if err == nil {
			return bad() // {"base64": null}
		}
		return nil, err
	}
	return bad()
}
