package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jncss/goisam"
)

const (
	// maxCell is the maximum width of a column.
	maxCell = 40
	null    = "NULL"
)

// showSample is how many records are looked at to decide the width of the
// columns. The others are written as they are read.
var showSample = 1000

type showOptions struct {
	path, table string
	conds       []string
	limit       int
	index       string
	reverse     bool
	times       []string
}

// parseShow reads the arguments of show. The options can go anywhere.
func parseShow(args []string) (o showOptions, err error) {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.IntVar(&o.limit, "n", 20, "")
	fs.StringVar(&o.index, "i", "", "")
	fs.BoolVar(&o.reverse, "r", false, "")
	times := fs.String("t", "", "")
	var rest []string
	for {
		if err := fs.Parse(args); err != nil {
			return o, err
		}
		if fs.NArg() == 0 {
			break
		}
		rest = append(rest, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if *times != "" {
		o.times = strings.Split(*times, ",")
	}
	switch {
	case len(rest) == 0:
		return o, errors.New("the file is missing")
	case len(rest) == 1 && fs.NFlag() > 0:
		return o, errors.New("the options are for viewing a table, and none is given")
	case o.limit < 0:
		return o, errors.New("-n cannot be negative")
	}
	o.path = rest[0]
	if len(rest) > 1 {
		o.table, o.conds = rest[1], rest[2:]
	}
	return o, nil
}

func show(db *goisam.DB, out io.Writer, o showOptions) error {
	return db.View(func(tx *goisam.Tx) error {
		if o.table != "" {
			t, err := tx.Table(o.table)
			if err != nil {
				return err
			}
			return showRows(t, out, o)
		}
		names, err := tx.Tables()
		if err != nil {
			return err
		}
		if len(names) == 0 {
			fmt.Fprintln(out, "there are no tables")
		}
		for i, name := range names {
			if i > 0 {
				fmt.Fprintln(out)
			}
			t, err := tx.Table(name)
			if err == nil {
				err = showTable(t, out)
			}
			if err != nil {
				return fmt.Errorf("table %q: %w", name, err)
			}
		}
		return nil
	})
}

// showTable writes the fields and the indexes of a table, and how many records
// it has.
func showTable(t *goisam.Table, out io.Writer) error {
	d, err := t.Def()
	if err != nil {
		return err
	}
	c, err := t.Cursor("")
	if err != nil {
		return err
	}
	n := 0
	for ok := c.First(); ok; ok = c.Next() {
		n++
	}
	if err := c.Err(); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: %s\n", clean(d.Name), plural(n, "record", "records"))

	var rows [][]string
	for _, f := range d.Fields {
		var notes []string
		if i := slices.IndexFunc(d.Key, func(k goisam.KeyField) bool { return k.Name == f.Name }); i >= 0 {
			note := "key"
			if len(d.Key) > 1 {
				note += " " + strconv.Itoa(i+1)
			}
			if d.Key[i].Desc {
				note += " desc"
			}
			notes = append(notes, note)
		}
		if f.Time {
			notes = append(notes, "date")
		}
		if f.Serial {
			notes = append(notes, fmt.Sprintf("serial (last: %d)", t.LastSerial()))
		}
		if f.Nullable {
			notes = append(notes, "allows NULL")
		}
		if f.Ref != "" {
			note := "ref " + clean(f.Ref)
			if f.Cascade {
				note += " cascade"
			}
			notes = append(notes, note)
		}
		rows = append(rows, []string{clean(f.Name), f.Kind.String(), strings.Join(notes, ", ")})
	}
	for _, ix := range d.Indexes {
		var parts []string
		for _, k := range ix.Fields {
			p := clean(k.Name)
			if k.Text {
				p += " (text)"
			}
			if k.Desc {
				p += " (desc)"
			}
			parts = append(parts, p)
		}
		kind := "index"
		if ix.Unique {
			kind = "unique index"
		}
		rows = append(rows, []string{clean(ix.Name), kind, strings.Join(parts, ", ")})
	}
	w := widths(rows)
	for _, r := range rows {
		writeRow(out, "  ", r, w, nil)
	}
	return nil
}

// cond is a condition from the command line: field=value or field~text.
type cond struct {
	pos   int
	equal bool
	val   any    // of field=value
	text  string // of field~text, simplified
}

type shower struct {
	fields []goisam.Field
	isTime []bool
}

func showRows(t *goisam.Table, out io.Writer, o showOptions) error {
	d, err := t.Def()
	if err != nil {
		return err
	}
	s := shower{d.Fields, make([]bool, len(d.Fields))}
	for i, f := range d.Fields {
		s.isTime[i] = f.Time
	}
	for _, name := range o.times {
		i := s.field(name)
		if i < 0 {
			return fmt.Errorf("-t: the table has no field %q", name)
		}
		if d.Fields[i].Kind != goisam.Int64 {
			return fmt.Errorf("-t: field %q is %v, and dates are stored as int64", name, d.Fields[i].Kind)
		}
		s.isTime[i] = true
	}
	var conds []cond
	equal := map[string]any{}
	for _, arg := range o.conds {
		c, err := s.parseCond(arg)
		if err != nil {
			return err
		}
		conds = append(conds, c)
		if c.equal {
			equal[d.Fields[c.pos].Name] = c.val
		}
	}

	index, prefix := chooseKey(d, o.index, equal)
	c, err := t.Cursor(index)
	if err != nil {
		return err
	}
	start, next := c.Seek, c.Next
	if o.reverse {
		start, next = c.SeekLE, c.Prev
	}

	// With the whole primary key there can only be one: it is shown in full.
	single := len(leading(d.Key, equal)) == len(d.Key)

	p := printer{out: out}
	for _, f := range d.Fields {
		p.header = append(p.header, clean(f.Name))
		p.right = append(p.right, f.Kind == goisam.Int64 || f.Kind == goisam.Uint64 || f.Kind == goisam.Float64)
	}
	found, more := 0, false
	for ok := start(prefix...); ok && c.Matches(prefix...); ok = next() {
		row, err := c.Row()
		if err != nil {
			return err
		}
		if !s.matches(row, conds) {
			continue
		}
		if more = o.limit > 0 && found == o.limit; more {
			break
		}
		found++
		if single {
			var rows [][]string
			for i, v := range row {
				rows = append(rows, []string{p.header[i], s.format(i, v)})
			}
			w := widths(rows)
			for _, r := range rows {
				writeRow(out, "", r, w, nil)
			}
			continue
		}
		cells := make([]string, len(row))
		for i, v := range row {
			cells[i] = shorten(s.format(i, v))
		}
		if err := p.add(cells); err != nil {
			return err
		}
	}
	if err := c.Err(); err != nil {
		return err
	}
	if err := p.flush(); err != nil {
		return err
	}
	switch {
	case found == 0:
		fmt.Fprintln(out, "no records")
	case more:
		fmt.Fprintf(out, "\n%s; there are more (-n 0 to see them all)\n", plural(found, "record", "records"))
	case !single:
		fmt.Fprintf(out, "\n%s\n", plural(found, "record", "records"))
	}
	return nil
}

// chooseKey chooses the key with the most known fields at its beginning, and
// returns their values: "" is the primary one. If index is not empty, it must
// be that one. It is used to read few records; all the conditions are checked
// again on each of them.
func chooseKey(d goisam.Def, index string, equal map[string]any) (string, []any) {
	var prefix []any
	if index == "" {
		prefix = leading(d.Key, equal)
	}
	best := index
	for _, ix := range d.Indexes {
		if index != "" && ix.Name != index {
			continue
		}
		if p := leading(ix.Fields, equal); len(p) > len(prefix) {
			best, prefix = ix.Name, p
		}
	}
	return best, prefix
}

// leading returns the known values of the first fields of a key.
func leading(key []goisam.KeyField, equal map[string]any) (vals []any) {
	for _, k := range key {
		v, ok := equal[k.Name]
		if !ok {
			break
		}
		vals = append(vals, v)
	}
	return vals
}

func (s shower) field(name string) int {
	return slices.IndexFunc(s.fields, func(f goisam.Field) bool { return f.Name == name })
}

func (s shower) parseCond(arg string) (cond, error) {
	// The name of a field can have any character: each separator is tried.
	for i, r := range arg {
		if r != '=' && r != '~' {
			continue
		}
		pos, val := s.field(arg[:i]), arg[i+1:]
		if pos < 0 {
			continue
		}
		if r == '~' {
			return cond{pos: pos, text: goisam.Fold(val)}, nil
		}
		v, err := s.parse(pos, val)
		if err != nil {
			return cond{}, fmt.Errorf("%q: %w", arg, err)
		}
		return cond{pos: pos, equal: true, val: v}, nil
	}
	if i := strings.IndexAny(arg, "=~"); i >= 0 {
		return cond{}, fmt.Errorf("the table has no field %q", arg[:i])
	}
	return cond{}, fmt.Errorf("%q is not a condition: it must be field=value or field~text", arg)
}

// timeLayouts are the ways to write a date, always in UTC.
var timeLayouts = []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02"}

// parse reads a value as format writes it.
func (s shower) parse(pos int, val string) (v any, err error) {
	f := s.fields[pos]
	if val == null && (f.Nullable || f.Kind != goisam.String) {
		if !f.Nullable {
			return nil, errors.New("this field does not allow NULL")
		}
		return nil, nil
	}
	switch f.Kind {
	case goisam.Int64:
		if s.isTime[pos] {
			for _, l := range timeLayouts {
				if t, err := time.Parse(l, val); err == nil {
					return t.UnixMicro(), nil
				}
			}
			return nil, errors.New("the date must be like 2026-12-31 or 2026-12-31 23:59:59")
		}
		v, err = strconv.ParseInt(val, 10, 64)
	case goisam.Uint64:
		v, err = strconv.ParseUint(val, 10, 64)
	case goisam.Float64:
		v, err = strconv.ParseFloat(val, 64)
	case goisam.Bool:
		v, err = strconv.ParseBool(val)
	case goisam.Bytes:
		v, err = hex.DecodeString(strings.TrimPrefix(val, "0x"))
	default:
		return val, nil
	}
	if err != nil {
		return nil, fmt.Errorf("it is not a valid %v", f.Kind)
	}
	return v, nil
}

func (s shower) matches(row []any, conds []cond) bool {
	for _, c := range conds {
		v := row[c.pos]
		if c.equal {
			if !same(v, c.val) {
				return false
			}
			continue
		}
		text, ok := v.(string)
		if !ok {
			text = s.format(c.pos, v)
		}
		if v == nil || !strings.Contains(goisam.Fold(text), c.text) {
			return false
		}
	}
	return true
}

func same(a, b any) bool {
	switch x := a.(type) {
	case []byte:
		y, ok := b.([]byte)
		return ok && bytes.Equal(x, y)
	case float64:
		y, ok := b.(float64)
		return ok && (x == y || math.IsNaN(x) && math.IsNaN(y))
	}
	if _, ok := b.([]byte); ok {
		return false
	}
	return a == b
}

func (s shower) format(pos int, v any) string {
	switch x := v.(type) {
	case nil:
		return null
	case int64:
		if s.isTime[pos] {
			return time.UnixMicro(x).UTC().Format("2006-01-02 15:04:05.999999")
		}
	case []byte:
		return "0x" + hex.EncodeToString(x)
	case string:
		if x == "" || x == null { // so that it is not mistaken for a NULL or for nothing
			return strconv.Quote(x)
		}
		return clean(x)
	}
	return fmt.Sprint(v)
}

// clean writes as \n or \x1b the characters that would break the columns or
// that the terminal could take as commands.
func clean(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return s
	}
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError && n == 1 {
			fmt.Fprintf(&b, `\x%02x`, s[0])
		} else if unicode.IsPrint(r) {
			b.WriteRune(r)
		} else {
			b.WriteString(strings.Trim(strconv.QuoteRune(r), "'"))
		}
		s = s[n:]
	}
	return b.String()
}

// width counts the characters that take up space.
func width(s string) int {
	n := 0
	for _, r := range s {
		if !unicode.Is(unicode.Mn, r) {
			n++
		}
	}
	return n
}

func shorten(s string) string {
	if width(s) <= maxCell {
		return s
	}
	n := 0
	for i, r := range s {
		if !unicode.Is(unicode.Mn, r) {
			if n++; n == maxCell {
				return s[:i] + "…"
			}
		}
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprint(n, " ", many)
}

func widths(rows [][]string) []int {
	w := make([]int, len(rows[0]))
	for _, r := range rows {
		for i, s := range r {
			w[i] = max(w[i], width(s))
		}
	}
	return w
}

func writeRow(out io.Writer, indent string, cells []string, w []int, right []bool) error {
	var b strings.Builder
	b.WriteString(indent)
	for i, s := range cells {
		if i > 0 {
			b.WriteString("  ")
		}
		pad := strings.Repeat(" ", max(0, w[i]-width(s)))
		if right != nil && right[i] {
			b.WriteString(pad)
			b.WriteString(s)
		} else {
			b.WriteString(s)
			b.WriteString(pad)
		}
	}
	_, err := fmt.Fprintln(out, strings.TrimRight(b.String(), " "))
	return err
}

// printer writes a table in columns.
type printer struct {
	out    io.Writer
	header []string
	right  []bool
	rows   [][]string
	w      []int // nil until it is known
}

func (p *printer) add(row []string) error {
	if p.w != nil {
		return writeRow(p.out, "", row, p.w, p.right)
	}
	if p.rows = append(p.rows, row); len(p.rows) == showSample {
		return p.flush()
	}
	return nil
}

func (p *printer) flush() error {
	if len(p.rows) == 0 {
		return nil
	}
	p.w = widths(append(p.rows, p.header))
	line := make([]string, len(p.w))
	for i, n := range p.w {
		line[i] = strings.Repeat("─", n)
	}
	for _, r := range append([][]string{p.header, line}, p.rows...) {
		if err := writeRow(p.out, "", r, p.w, p.right); err != nil {
			return err
		}
	}
	p.rows = nil
	return nil
}
