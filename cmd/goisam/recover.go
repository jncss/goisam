package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jncss/goisam"
	"github.com/jncss/goisam/internal/pager"
	"github.com/jncss/goisam/internal/table"
)

// maxMissing is how many missing records of each table are listed.
const maxMissing = 100

// recoverFile saves in a new file what can be read of a damaged one, and tells
// what is missing. The new one is checked, and only gets its name when it is
// complete.
func recoverFile(path, to string, out io.Writer) (err error) {
	src, err := pager.OpenSalvage(path)
	if err != nil {
		if errors.Is(err, pager.ErrCorrupt) && isGzip(path) {
			return fmt.Errorf("%s is a compressed backup: to open it, it has to be restored with goisam restore", path)
		}
		return err
	}
	defer src.Close()

	tmp := to + ".tmp"
	for _, p := range []string{to, tmp} {
		if _, err := os.Lstat(p); err == nil {
			return fmt.Errorf("%s already exists", p)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	dst, err := pager.Create(tmp, &pager.Options{PageSize: src.States()[0].PageSize(), FileMode: src.Mode() | 0o600})
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(tmp)
		}
	}()
	report, err := table.Salvage(src, dst)
	if e := dst.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if len(report.Tables) == 0 && (report.Catalog || len(report.Lost) > 0) {
		return errors.New("nothing can be saved: the list of tables is lost")
	}
	db, err := goisam.Open(tmp, &goisam.Options{ReadOnly: true})
	if err != nil {
		return err
	}
	err = db.Check()
	if e := db.Close(); err == nil {
		err = e
	}
	if err != nil {
		return fmt.Errorf("the new file is not correct: %w", err)
	}
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("%s already exists", to)
	}
	if err := pager.Publish(tmp, to); err != nil { // it could have appeared meanwhile
		return err
	}
	pager.SyncDir(to)
	return writeReport(out, to, report, src.Damaged())
}

func isGzip(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 2)
	_, err = io.ReadFull(f, b)
	return err == nil && bytes.Equal(b, []byte{0x1f, 0x8b})
}

func writeReport(out io.Writer, to string, r *table.SalvageReport, damaged []pager.PageID) error {
	var b bytes.Buffer
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	complete := !r.Catalog && len(r.Lost) == 0
	for _, t := range r.Tables {
		p("%s: %s saved", clean(t.Name), plural(t.Saved, "record", "records"))
		if t.OldTable {
			p("  the whole table is as it was before the last change to the file")
		} else if t.Old > 0 {
			p("  %d of them as they were before the last change to the file", t.Old)
		}
		if n := len(t.Missing); n > 0 {
			p("  %s missing:", plural(n, "record is", "records are"))
			for i, k := range t.Missing {
				if i == maxMissing {
					p("    and %d more", n-i)
					break
				}
				p("    %s", keyText(t.Key, k))
			}
		}
		for i, g := range t.Gaps {
			if i == maxMissing {
				p("  and in %d more places", len(t.Gaps)-i)
				break
			}
			switch {
			case g.After == nil && g.Before == nil:
				p("  there could be more, and it is not known which")
			case g.After == nil:
				p("  there could be more before %s", keyText(t.Key, g.Before))
			case g.Before == nil:
				p("  there could be more after %s", keyText(t.Key, g.After))
			default:
				p("  there could be more between %s and %s", keyText(t.Key, g.After), keyText(t.Key, g.Before))
			}
		}
		for _, f := range t.Refs {
			p("  %s no longer has ref=%s: %s", clean(f.Field), clean(f.Table), clean(strings.TrimPrefix(f.Err.Error(), "goisam: ")))
		}
		if t.OldTable || t.Old > 0 || len(t.Missing)+len(t.Gaps)+len(t.Refs) > 0 {
			complete = false
		}
	}
	for _, name := range r.Lost {
		p("%s: the table is lost", clean(name))
	}
	if r.Catalog {
		p("a part of the list of tables is lost: there could be more tables")
	}
	if len(damaged) > 0 {
		s := make([]string, 0, len(damaged))
		for i, id := range damaged {
			if s = append(s, fmt.Sprint(id)); i == 20 {
				s[i] = "..."
				break
			}
		}
		p("%s cannot be read: %s", plural(len(damaged), "page", "pages"), strings.Join(s, ", "))
		if damaged[0] < pager.MetaPages {
			p("one of them says which was the last change to the file: that change could be missing")
			complete = false
		}
	}
	if complete {
		p("ok: %s has everything", to)
	} else {
		p("incomplete: %s has all that could be saved", to)
	}
	_, err := out.Write(b.Bytes())
	return err
}

// keyText writes a primary key as field=value.
func keyText(fields []string, key []any) string {
	var s []string
	for i, v := range key {
		b, err := json.Marshal(jsonValue(v))
		if err != nil {
			b = []byte("?")
		}
		s = append(s, clean(fields[i])+"="+clean(string(b)))
	}
	return strings.Join(s, " ")
}
