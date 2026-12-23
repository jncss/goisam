package goisam

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"unicode/utf8"
)

// Dump writes the tables as JSON, one object per line, in the order of the
// primary key: first a line with the name and the definition of the table, and
// then one per record. Without names, it writes all the tables. A line at the
// start and another at the end, with how many tables and records there are,
// let Load notice a dump that has been cut. Everything comes from the same
// moment, while the database is in use, and Load makes it again.
//
// Unlike a backup, the text does not depend on the format of the file: it can
// be read by any program, and loaded by any version of goisam.
func (db *DB) Dump(w io.Writer, tables ...string) error {
	out := bufio.NewWriter(w)
	err := db.View(func(tx *Tx) error {
		names := tables
		if len(names) == 0 {
			var err error
			if names, err = tx.Tables(); err != nil {
				return err
			}
		}
		for _, name := range names { // before writing anything
			if _, err := tx.Table(name); err != nil {
				return fmt.Errorf("goisam: dumping table %q: %w", name, err)
			}
		}
		enc := json.NewEncoder(out)
		if err := enc.Encode(map[string]dumpStart{"dump": {dumpFormat}}); err != nil {
			return err
		}
		end := dumpEnd{Tables: len(names)}
		for _, name := range names {
			n, err := dumpTable(tx, out, name)
			if err != nil {
				return fmt.Errorf("goisam: dumping table %q: %w", name, err)
			}
			end.Records += n
		}
		return enc.Encode(map[string]dumpEnd{"end": end})
	})
	if err != nil {
		return err
	}
	return out.Flush()
}

type (
	jsonHeader struct {
		Table      string  `json:"table"`
		Definition jsonDef `json:"definition"`

		// LastSerial is the last value assigned, which can be greater than that of any
		// record.
		LastSerial int64 `json:"last_serial,omitempty"`
	}
	jsonDef struct {
		Fields  []jsonField `json:"fields"`
		Key     []jsonKey   `json:"key"`
		Indexes []jsonIndex `json:"indexes,omitempty"`
	}
	jsonField struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Nullable bool   `json:"nullable,omitempty"`
		Serial   bool   `json:"serial,omitempty"`
		Ref      string `json:"ref,omitempty"`
		Cascade  bool   `json:"cascade,omitempty"`
		Time     bool   `json:"time,omitempty"`
		Default  any    `json:"default,omitempty"`
	}
	jsonKey struct {
		Field string `json:"field"`
		Desc  bool   `json:"desc,omitempty"`
		Text  bool   `json:"text,omitempty"`
	}
	jsonIndex struct {
		Name   string    `json:"name"`
		Fields []jsonKey `json:"fields"`
		Unique bool      `json:"unique,omitempty"`
	}
)

func newHeader(d Def) jsonHeader {
	keys := func(in []KeyField) (out []jsonKey) {
		for _, k := range in {
			out = append(out, jsonKey{k.Name, k.Desc, k.Text})
		}
		return out
	}
	h := jsonHeader{Table: d.Name, Definition: jsonDef{Key: keys(d.Key)}}
	for _, f := range d.Fields {
		h.Definition.Fields = append(h.Definition.Fields, jsonField{f.Name, f.Kind.String(), f.Nullable, f.Serial, f.Ref, f.Cascade, f.Time, jsonValue(f.Default)})
	}
	for _, ix := range d.Indexes {
		h.Definition.Indexes = append(h.Definition.Indexes, jsonIndex{ix.Name, keys(ix.Fields), ix.Unique})
	}
	return h
}

// dumpTable writes a table and tells how many records it has written.
func dumpTable(tx *Tx, out *bufio.Writer, name string) (n int, err error) {
	t, err := tx.Table(name)
	if err != nil {
		return n, err
	}
	d, err := t.Def()
	if err != nil {
		return n, err
	}
	h := newHeader(d)
	h.LastSerial = t.LastSerial()
	labels := make([][]byte, len(d.Fields)) // names already encoded
	for i, f := range d.Fields {
		if labels[i], err = json.Marshal(f.Name); err != nil {
			return n, err
		}
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(h); err != nil {
		return n, err
	}

	c, err := t.Cursor("")
	if err != nil {
		return n, err
	}
	for ok := c.First(); ok; ok = c.Next() {
		row, err := c.Row()
		if err != nil {
			return n, err
		}
		// By hand and not with a map, to keep the order of the fields.
		for i, v := range row {
			out.WriteByte("{,"[min(i, 1)])
			out.Write(labels[i])
			out.WriteByte(':')
			b, err := json.Marshal(jsonValue(v))
			if err != nil {
				return n, err
			}
			out.Write(b)
		}
		// A write error stays in the bufio.Writer and comes out here.
		if _, err := out.WriteString("}\n"); err != nil {
			return n, err
		}
		n++
	}
	return n, c.Err()
}

// jsonValue adapts the values that JSON cannot represent.
func jsonValue(v any) any {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return fmt.Sprint(x)
		}
	case string:
		if !utf8.ValidString(x) {
			return map[string]string{"base64": base64.StdEncoding.EncodeToString([]byte(x))}
		}
	}
	return v
}
