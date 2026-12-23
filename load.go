package goisam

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

	"github.com/jncss/goisam/internal/pager"
)

// loadBatch is roughly how many bytes of input are loaded in each transaction
// when the file is new: the new pages are in memory until the commit.
var loadBatch = 16 << 20

// LoadStats tells what Load has loaded.
type LoadStats struct {
	Tables  int // how many headers of tables it read, counting repeated ones
	Records int
}

// Load loads what Dump writes into the database path. A line can also be written
// by hand: the fields of a record in any order, without the nullable ones and
// without the serial, which then takes the next value.
//
// If the file does not exist, Load creates it: it fills it under the name
// path+".load", in several transactions, and when it is complete it makes path
// with CopyTo, compact. If it already exists, it creates the tables that are
// missing and adds the records to those that are there, which must have the same
// definition; then everything goes in a single transaction. Either everything is
// loaded or nothing is, and the error tells the line. A dump that has been cut,
// whose line {"end": ...} is missing or does not match, does not load.
func Load(path string, r io.Reader) (LoadStats, error) {
	st, err := load(path, r)
	if err != nil {
		return LoadStats{}, fmt.Errorf("goisam: loading %s: %w", path, err)
	}
	return st, nil
}

// Load loads what Dump writes into this database, while it is in use. It is like
// the function Load with a file that exists: it creates the tables that are
// missing and adds the records to those that are there, which must have the same
// definition. If a Store of a table is to be opened with a struct that is not
// exactly the one of the dump, load first and open it afterwards: OpenStore
// adapts the table.
//
// Everything goes in a single Update: either everything is loaded or nothing is,
// and nobody else can write until r ends. Within an Update it returns
// ErrNeedWith.
func (db *DB) Load(r io.Reader) (LoadStats, error) {
	l := &loader{in: bufio.NewReader(r), limit: math.MaxInt}
	err := db.Update(l.batch)
	if err == nil && l.tables == 0 {
		err = errNoTables
	}
	if err != nil {
		return LoadStats{}, fmt.Errorf("goisam: loading: %w", err)
	}
	return LoadStats{l.tables, l.rows}, nil
}

var errNoTables = errors.New("the input has no tables")

func load(path string, in io.Reader) (st LoadStats, err error) {
	l := &loader{in: bufio.NewReader(in), limit: math.MaxInt}
	target := path
	_, err = os.Stat(path)
	isNew := errors.Is(err, os.ErrNotExist)
	if err != nil && !isNew {
		return st, err
	}
	if isNew {
		target += ".load"
		l.limit = loadBatch
		if _, err := os.Lstat(target); err == nil {
			return st, fmt.Errorf("%s already exists: another load is running, or one was left halfway", target)
		}
	}
	var db *DB
	if isNew {
		db, err = Open(target, nil)
	} else {
		// If some program uses it in shared mode, it is opened the same way.
		_, e := os.Stat(path + pager.ReadersSuffix)
		db, err = Open(target, &Options{MustExist: true, Shared: e == nil})
	}
	if err != nil {
		return st, err
	}
	for err == nil && !l.eof {
		err = db.Update(l.batch)
	}
	if err == nil && l.tables == 0 {
		err = errNoTables
	}
	if e := db.Close(); err == nil {
		err = e
	}
	if isNew {
		if err == nil {
			err = compactTo(target, path)
		}
		os.Remove(target)
	}
	if err != nil {
		return st, err
	}
	return LoadStats{l.tables, l.rows}, nil
}

// compactTo copies the file that has just been loaded to path, with full pages:
// loading in the order of the key leaves them half empty.
func compactTo(loaded, path string) error {
	db, err := Open(loaded, &Options{MustExist: true, NoSync: true})
	if err != nil {
		return err
	}
	err = db.CopyTo(path)
	if e := db.Close(); err == nil {
		err = e
	}
	return err
}

type loader struct {
	in    *bufio.Reader
	limit int
	eof   bool
	line  int

	name   string // current table
	fields []Field

	// refs are the tables with references, which are set at the end: the table they
	// refer to, or the record, can come later.
	refs map[string][]Field

	tables, rows int

	// inDump is whether a line {"dump": ...} has come without its {"end": ...};
	// dumpTables and dumpRows are what has come since.
	inDump               bool
	dumpTables, dumpRows int
}

// The format of the lines that Dump writes at the start and at the end.
const dumpFormat = 1

type (
	dumpStart struct {
		Format int `json:"format"`
	}
	dumpEnd struct {
		Tables  int `json:"tables"`
		Records int `json:"records"`
	}
)

// batch reads lines until there are none left or the limit is passed.
func (l *loader) batch(tx *Tx) error {
	var t *Table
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
			if l.inDump {
				return fmt.Errorf(`line %d: the dump is incomplete: the line {"end": ...} is missing`, l.line)
			}
			return l.addRefs(tx)
		}
	}
	return nil
}

// addRefs sets the references, and checks that all the records comply with
// them.
func (l *loader) addRefs(tx *Tx) error {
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
func (l *loader) load(tx *Tx, t *Table, line []byte) (*Table, error) {
	obj, err := parseObject(line)
	if err != nil {
		return nil, err
	}
	if name, ok := isMark(obj); ok {
		return nil, l.mark(name, obj[name])
	}
	if isHeader(obj) {
		l.dumpTables++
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
	l.dumpRows++
	return t, t.Insert(row...)
}

// isMark tells whether a line is the start or the end of a dump. A record
// cannot look like one: the value of a field is never an object, except
// {"base64": ...}.
func isMark(obj map[string]json.RawMessage) (string, bool) {
	for name, raw := range obj {
		if len(obj) != 1 || (name != "dump" && name != "end") || len(raw) == 0 || raw[0] != '{' {
			return "", false
		}
		v, err := parseObject(raw)
		return name, err == nil && v["base64"] == nil
	}
	return "", false
}

// mark processes the line {"dump": ...} or {"end": ...}: the end of a dump
// tells how many tables and records it has, so that one that has been cut is
// noticed.
func (l *loader) mark(name string, raw json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if name == "dump" {
		var v dumpStart
		if err := dec.Decode(&v); err != nil {
			return err
		}
		if v.Format != dumpFormat {
			return fmt.Errorf("format %d of dump: it was made by a newer goisam", v.Format)
		}
		if l.inDump {
			return errors.New(`the dump before is incomplete: the line {"end": ...} is missing`)
		}
		l.inDump, l.dumpTables, l.dumpRows = true, 0, 0
	} else {
		var v dumpEnd
		if err := dec.Decode(&v); err != nil {
			return err
		}
		if !l.inDump {
			return errors.New(`the line {"end": ...} has no {"dump": ...} before`)
		}
		if v.Tables != l.dumpTables || v.Records != l.dumpRows {
			return fmt.Errorf("the dump is incomplete: it has %d tables and %d records, and %d and %d have come", v.Tables, v.Records, l.dumpTables, l.dumpRows)
		}
		l.inDump = false
	}
	l.name = "" // a record needs a header first
	return nil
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
func (l *loader) startTable(tx *Tx, line []byte) (*Table, error) {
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
	if errors.Is(err, ErrNoTable) {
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
				l.refs = map[string][]Field{}
			}
			l.refs[d.Name] = slices.DeleteFunc(slices.Clone(d.Fields), func(f Field) bool { return f.Ref == "" })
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

func withoutRefs(d Def) Def {
	d.Fields = slices.Clone(d.Fields)
	for i := range d.Fields {
		d.Fields[i].Ref, d.Fields[i].Cascade = "", false
	}
	return d
}

// adopt checks that a table that already exists is like d, and removes its
// references until the end.
func (l *loader) adopt(t *Table, d Def) error {
	old, err := t.Def()
	if err != nil {
		return err
	}
	var dates []string         // fields that only the dump knows to be dates
	if l.refs[d.Name] != nil { // it had already come up: it does not have them
		old, d = withoutRefs(old), withoutRefs(d)
	}
	// A dump from before Field.Time does not have it: that is no difference, and
	// the table keeps what either of them knows.
	d.Fields = slices.Clone(d.Fields)
	for i := range d.Fields {
		at := slices.IndexFunc(old.Fields, func(f Field) bool { return f.Name == d.Fields[i].Name })
		if at < 0 || old.Fields[at].Time == d.Fields[i].Time {
			continue
		}
		if d.Fields[i].Time {
			dates = append(dates, d.Fields[i].Name)
		}
		d.Fields[i].Time = old.Fields[at].Time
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
	for _, name := range dates {
		if err := t.SetTime(name, true); err != nil {
			return err
		}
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

func (h *jsonHeader) def() (Def, error) {
	keys := func(in []jsonKey) (out []KeyField) {
		for _, k := range in {
			out = append(out, KeyField{Name: k.Field, Desc: k.Desc, Text: k.Text})
		}
		return out
	}
	d := Def{Name: h.Table, Key: keys(h.Definition.Key)}
	for _, c := range h.Definition.Fields {
		f := Field{Name: c.Name, Nullable: c.Nullable, Serial: c.Serial, Ref: c.Ref, Cascade: c.Cascade, Time: c.Time}
		i := slices.IndexFunc(kinds, func(k Kind) bool { return k.String() == c.Type })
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
		d.Indexes = append(d.Indexes, Index{Name: ix.Name, Fields: keys(ix.Fields), Unique: ix.Unique})
	}
	return d, nil
}

var kinds = []Kind{Int64, Uint64, Float64, String, Bytes, Bool}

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
func parseValue(k Kind, raw json.RawMessage) (any, error) {
	if string(raw) == "null" {
		return nil, nil
	}
	bad := func() (any, error) { return nil, fmt.Errorf("%.40s is not a valid %v", raw, k) }
	var s string
	isString := json.Unmarshal(raw, &s) == nil
	switch k {
	case Int64:
		var v int64
		if json.Unmarshal(raw, &v) != nil {
			return bad()
		}
		return v, nil
	case Uint64:
		var v uint64
		if json.Unmarshal(raw, &v) != nil {
			return bad()
		}
		return v, nil
	case Bool:
		var v bool
		if json.Unmarshal(raw, &v) != nil {
			return bad()
		}
		return v, nil
	case Float64:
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
	case Bytes:
		if !isString {
			return bad()
		}
		v, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("invalid base64: %w", err)
		}
		return v, nil
	case String:
		if isString {
			return s, nil
		}
		obj, err := parseObject(raw)
		if err != nil || len(obj) != 1 || obj["base64"] == nil {
			return bad()
		}
		v, err := parseValue(Bytes, obj["base64"])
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
