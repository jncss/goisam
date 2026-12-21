// The goisam command shows, checks, dumps, loads, compacts, backs up and restores
// goisam files, drops and renames tables, and writes their Go structs.
//
//	goisam show file [table]        shows the tables, or the records of one
//	goisam check file               checks that the file is correct
//	goisam dump file [table]        dumps the tables as JSON, one object per line
//	goisam load file [input]        loads what dump has written
//	goisam compact file new         copies the file to a new one without free space
//	goisam backup file folder [n]   makes a compressed backup of it in the folder
//	goisam restore backup new       makes a file from a backup
//	goisam recover file new         saves what it can of a damaged file
//	goisam drop file table...       drops tables with all their records
//	goisam rename file table new    changes the name of a table
//	goisam clear file table...      deletes all the records of tables
//	goisam struct file [table...]   writes the Go structs of the tables
package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jncss/goisam"
	"github.com/jncss/goisam/internal/pager"
)

const usage = `Usage:
  goisam show [options] file [table [condition...]]
                                shows the tables, or the records of one
  goisam check file             checks that the file is correct
  goisam dump file [table]      dumps the tables as JSON, one object per line
  goisam load file [input]      loads what dump has written
  goisam compact file new       copies the file to a new one without free space
  goisam backup file folder [n]
                                makes a compressed backup of it in the folder
  goisam restore backup new     makes a file from a backup
  goisam recover file new       saves what it can of a damaged file
  goisam drop file table...     drops tables with all their records
  goisam rename file table new  changes the name of a table
  goisam clear file table...    deletes all the records of tables
  goisam struct [options] file [table...]
                                writes the Go structs of the tables

show without a table tells which fields, indexes and records each one has. With a
table, it shows its records in columns. The conditions, which must all be met, are:
  field=value  is exactly this value (NULL if it has none)
  field~text   contains this text, ignoring case and accents
With the whole primary key, it shows the full record, without shortening anything.
Options:
  -n 20        how many records, at most (0 = all)
  -i index     in the order of this index
  -r           starting from the end
  -t field,... int64 fields that are dates (time.Time), in UTC

dump writes, for each table, a line {"table": ..., "definition": ...} and then one
line per record. Bytes fields are in base64. Strings that are not UTF-8 are dumped as
{"base64": ...}, and NaN and the infinities as strings.

load reads this format, from a file or from standard input. It creates the file and
the tables that do not exist. If a table is already there, it must have the same
definition, and the records are added to it. If there is any error, nothing is loaded.
A field missing from a record is set to NULL or, if it is serial, takes the next
value.

compact does not touch the original file, and checks the new one before finishing.

backup puts the date in the name of the copy and checks it. The folder must exist.
With n, it keeps the n newest copies of this file and deletes the others. If a
program has the file open, it only works if it opened it in shared mode.

restore checks the new file, which must not exist, and does not touch the backup.

recover is for when a file is damaged and there is no good backup. It does not touch
it: it writes to a new file all the records that can be read, and tells which ones
are missing. What cannot be read is looked for as it was before the last change. If a
record that others refer to is lost, the reference is removed from the table. No
program can have the file open.

drop drops all the tables given or none. It fails if a table that stays refers to
one of them. There is no undo: make a backup first. The file does not shrink; the
space is reused, or compact recovers it.

clear is like drop, but the tables stay, empty, with their indexes.

struct writes, in Go, a struct for each table with the tags that make it, and the
struct for OpenAll. What the file does not keep, it guesses from the records: int64
fields whose values all look like dates are time.Time, and strings that are all JSON
are json.RawMessage with the json option. The names of the fields of int and
float types are int64, uint64 and float64. Options:
  -typed        also methods with types: Client(id) instead of Clients.Get(id),
                ClientsByCity(city), the references in both directions, and
                constants with the names of the tables and indexes
  -package p    the name of the package (main)
  -name Shop    the name of the struct with all the tables (that of the file)

rename does not touch the records, and the tables that refer to it are updated. The
programs must use the new name: with OpenAll, the tag goisam:"new,was=old" also
renames it by itself.
`

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var f func(db *goisam.DB) error
	writes := false // only drop and rename change the file
	out := bufio.NewWriter(stdout)
	path := ""
	if len(args) > 1 {
		path = args[1]
	}
	switch {
	case len(args) > 0 && args[0] == "show":
		o, err := parseShow(args[1:])
		if err != nil {
			if !errors.Is(err, flag.ErrHelp) {
				fmt.Fprintf(stderr, "goisam: show: %v\n\n", err)
			}
			fmt.Fprint(stderr, usage)
			return 2
		}
		path = o.path
		f = func(db *goisam.DB) error { return show(db, out, o) }
	case len(args) == 2 && args[0] == "check":
		f = func(db *goisam.DB) error { return check(db, out) }
	case (len(args) == 2 || len(args) == 3) && args[0] == "dump":
		f = func(db *goisam.DB) error { return dump(db, out, args[2:]) }
	case len(args) >= 3 && (args[0] == "drop" || args[0] == "clear"):
		writes = true
		f = func(db *goisam.DB) error { return drop(db, out, args[2:], args[0] == "clear") }
	case len(args) == 4 && args[0] == "rename":
		writes = true
		f = func(db *goisam.DB) error {
			if err := db.Update(func(tx *goisam.Tx) error { return tx.RenameTable(args[2], args[3]) }); err != nil {
				return err
			}
			_, err := fmt.Fprintf(out, "renamed: %s to %s\n", args[2], args[3])
			return err
		}
	case len(args) > 0 && args[0] == "struct":
		o, err := parseStruct(args[1:])
		if err != nil {
			if !errors.Is(err, flag.ErrHelp) {
				fmt.Fprintf(stderr, "goisam: struct: %v\n\n", err)
			}
			fmt.Fprint(stderr, usage)
			return 2
		}
		path = o.path
		f = func(db *goisam.DB) error { return genStruct(db, out, o) }
	case len(args) == 3 && args[0] == "compact":
		f = func(db *goisam.DB) error { return compact(db, out, args[2]) }
	case (len(args) == 3 || len(args) == 4) && args[0] == "backup":
		keep := 0
		if len(args) == 4 {
			var err error
			if keep, err = strconv.Atoi(args[3]); err != nil || keep < 1 {
				fmt.Fprintf(stderr, "goisam: %q is not a valid number of copies\n", args[3])
				return 2
			}
		}
		f = func(db *goisam.DB) error { return backup(db, out, args[2], keep) }
	case (len(args) == 2 || len(args) == 3) && args[0] == "load":
		if err := runLoad(args[1:], stdin, stdout); err != nil {
			return explain(stderr, err)
		}
		return 0
	case len(args) == 3 && args[0] == "restore":
		if err := goisam.Restore(args[1], args[2]); err != nil {
			return explain(stderr, err)
		}
		fmt.Fprintln(stdout, "ok:", args[2])
		return 0
	case len(args) == 3 && args[0] == "recover":
		err := recoverFile(args[1], args[2], out)
		if e := out.Flush(); err == nil {
			err = e
		}
		if err != nil {
			return explain(stderr, err)
		}
		return 0
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
	db, err := open(path, !writes)
	if err == nil {
		err = f(db)
		if e := out.Flush(); err == nil {
			err = e
		}
		db.Close()
	}
	if err != nil {
		return explain(stderr, err)
	}
	return 0
}

// explain writes the error and returns the exit code.
func explain(stderr io.Writer, err error) int {
	fmt.Fprintln(stderr, "goisam:", strings.TrimPrefix(err.Error(), "goisam: "))
	if errors.Is(err, goisam.ErrLocked) {
		fmt.Fprintln(stderr, "To do this while the program is running, it must open the file with Options.Shared. For backups, it can also call DB.Backup itself.")
	}
	return 1
}

// open opens a file that exists. If some program uses it in shared mode, the
// readers file is there and the file is opened the same way, so as not to
// disturb it.
func open(path string, readOnly bool) (*goisam.DB, error) {
	_, err := os.Stat(path + pager.ReadersSuffix)
	return goisam.Open(path, &goisam.Options{MustExist: true, ReadOnly: readOnly, Shared: err == nil})
}

func runLoad(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 2 {
		f, err := os.Open(args[1])
		if err != nil {
			return err
		}
		defer f.Close()
		in = f
	}
	return load(args[0], in, out)
}

func backup(db *goisam.DB, out io.Writer, dir string, keep int) error {
	path, err := db.Backup(dir, &goisam.BackupOptions{Keep: keep})
	if path != "" {
		fmt.Fprintln(out, "ok:", path)
	}
	return err
}

// drop drops the tables, or empties them with clear, in a single transaction.
// As one cannot be dropped while another refers to it, it goes round dropping
// those it can until none is left.
func drop(db *goisam.DB, out io.Writer, names []string, clear bool) error {
	verb := "dropped:"
	if clear {
		verb = "cleared:"
	}
	var done []string
	err := db.Update(func(tx *goisam.Tx) error {
		counts := map[string]int{}
		for _, name := range names {
			if _, dup := counts[name]; dup {
				return fmt.Errorf("table %q is given twice", name)
			}
			n, err := countRows(tx, name)
			if err != nil {
				return fmt.Errorf("table %q: %w", name, err)
			}
			counts[name] = n
		}
		left := names
		for len(left) > 0 {
			var next []string
			var last error
			for _, name := range left {
				var err error
				if clear {
					var t *goisam.Table
					if t, err = tx.Table(name); err == nil {
						err = t.Clear()
					}
				} else {
					err = tx.DropTable(name)
				}
				if errors.Is(err, goisam.ErrInUse) {
					next, last = append(next, name), err
				} else if err != nil {
					return fmt.Errorf("table %q: %w", name, err)
				} else {
					done = append(done, fmt.Sprintf("%s (%s)", name, plural(counts[name], "record", "records")))
				}
			}
			if len(next) == len(left) {
				return last
			}
			left = next
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, d := range done {
		fmt.Fprintln(out, verb, d)
	}
	return nil
}

func countRows(tx *goisam.Tx, name string) (int, error) {
	t, err := tx.Table(name)
	if err != nil {
		return 0, err
	}
	c, err := t.Cursor("")
	if err != nil {
		return 0, err
	}
	n := 0
	for ok := c.First(); ok; ok = c.Next() {
		n++
	}
	return n, c.Err()
}

func compact(db *goisam.DB, out io.Writer, path string) error {
	if err := db.CopyTo(path); err != nil {
		return err
	}
	// If the original had an index that did not match, so does the copy.
	dst, err := goisam.Open(path, &goisam.Options{ReadOnly: true})
	if err != nil {
		return err
	}
	defer dst.Close()
	if err := dst.Check(); err != nil {
		return fmt.Errorf("the copy %s is not correct: %w", path, err)
	}
	a, b := db.Stats(), dst.Stats()
	fmt.Fprintf(out, "ok: from %d to %d pages of %d bytes\n", a.NumPages, b.NumPages, b.PageSize)
	return nil
}

func check(db *goisam.DB, out io.Writer) error {
	if err := db.Check(); err != nil {
		return err
	}
	return db.View(func(tx *goisam.Tx) error {
		names, err := tx.Tables()
		if err != nil {
			return err
		}
		st := db.Stats()
		fmt.Fprintf(out, "ok: %s, %d pages of %d bytes (%d free), format %d\n",
			plural(len(names), "table", "tables"), st.NumPages, st.PageSize, st.FreePages+st.PendingPages, st.Format)
		return nil
	})
}

func dump(db *goisam.DB, out *bufio.Writer, names []string) error {
	return db.View(func(tx *goisam.Tx) error {
		if len(names) == 0 {
			var err error
			if names, err = tx.Tables(); err != nil {
				return err
			}
		}
		for _, name := range names {
			if err := dumpTable(tx, out, name); err != nil {
				return fmt.Errorf("table %q: %w", name, err)
			}
		}
		return nil
	})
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

func newHeader(d goisam.Def) jsonHeader {
	keys := func(in []goisam.KeyField) (out []jsonKey) {
		for _, k := range in {
			out = append(out, jsonKey{k.Name, k.Desc, k.Text})
		}
		return out
	}
	h := jsonHeader{Table: d.Name, Definition: jsonDef{Key: keys(d.Key)}}
	for _, f := range d.Fields {
		h.Definition.Fields = append(h.Definition.Fields, jsonField{f.Name, f.Kind.String(), f.Nullable, f.Serial, f.Ref, f.Cascade, jsonValue(f.Default)})
	}
	for _, ix := range d.Indexes {
		h.Definition.Indexes = append(h.Definition.Indexes, jsonIndex{ix.Name, keys(ix.Fields), ix.Unique})
	}
	return h
}

func dumpTable(tx *goisam.Tx, out *bufio.Writer, name string) error {
	t, err := tx.Table(name)
	if err != nil {
		return err
	}
	d, err := t.Def()
	if err != nil {
		return err
	}
	h := newHeader(d)
	h.LastSerial = t.LastSerial()
	labels := make([][]byte, len(d.Fields)) // names already encoded
	for i, f := range d.Fields {
		if labels[i], err = json.Marshal(f.Name); err != nil {
			return err
		}
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(h); err != nil {
		return err
	}

	c, err := t.Cursor("")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
		row, err := c.Row()
		if err != nil {
			return err
		}
		// By hand and not with a map, to keep the order of the fields.
		for i, v := range row {
			out.WriteByte("{,"[min(i, 1)])
			out.Write(labels[i])
			out.WriteByte(':')
			b, err := json.Marshal(jsonValue(v))
			if err != nil {
				return err
			}
			out.Write(b)
		}
		// A write error stays in the bufio.Writer and comes out here.
		if _, err := out.WriteString("}\n"); err != nil {
			return err
		}
	}
	return c.Err()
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
