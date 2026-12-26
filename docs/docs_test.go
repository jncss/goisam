// Package docs checks that the guide tells no lies: it compiles all the code
// fragments, runs the complete programs and compares the three languages.
package docs

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/format"
	"go/importer"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

type block struct {
	page string
	line int
	lang string
	code string
}

// languages are the folders of the guide. The first one is the reference.
var languages = []string{"en", "ca", "es"}

// translated returns the pages that are in every language, in the given one.
func translated(t *testing.T, lang string) []string {
	files, err := filepath.Glob(lang + "/*.md")
	if err != nil || len(files) < 12 {
		t.Fatal(lang, files, err)
	}
	if lang == languages[0] {
		return append(files, "../README.md", "../examples/shop/README.md")
	}
	return append(files, "../README."+lang+".md", "../examples/shop/README."+lang+".md")
}

func pages(t *testing.T) []string {
	out := []string{"../DESIGN.md"}
	for _, lang := range languages {
		out = append(out, translated(t, lang)...)
	}
	return out
}

func blocks(t *testing.T, page string) []block {
	b, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	var out []block
	var cur *block
	for i, l := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		switch {
		case !strings.HasPrefix(l, "```"):
			if cur != nil {
				cur.code += l + "\n"
			}
		case cur == nil:
			cur = &block{page: page, line: i + 1, lang: strings.TrimPrefix(l, "```")}
		default:
			out = append(out, *cur)
			cur = nil
		}
	}
	if cur != nil {
		t.Fatalf("%s:%d: unclosed block", page, cur.line)
	}
	return out
}

// prelude is what the guide takes for granted.
const prelude = `
type Client struct {
	ID       int64     ` + "`goisam:\"id,key,serial\"`" + `
	Name     string    ` + "`goisam:\"name,index=city_name:2\"`" + `
	City     string    ` + "`goisam:\"city,index,index=city_name:1\"`" + `
	TaxID    *string   ` + "`goisam:\"taxid,unique\"`" + `
	Age      int       ` + "`goisam:\"age\"`" + `
	Since    time.Time ` + "`goisam:\"since,index:desc\"`" + `
	Zone     int       ` + "`goisam:\"zone\"`" + `
	Inactive bool      ` + "`goisam:\"inactive\"`" + `
	Notes    string    ` + "`goisam:\"-\"`" + `
}

type Invoice struct {
	ID       int64     ` + "`goisam:\"id,key,serial\"`" + `
	ClientID int64     ` + "`goisam:\"client,index\"`" + `
	Date     time.Time ` + "`goisam:\"date\"`" + `
	Total    int64     ` + "`goisam:\"total\"`" + `
}

type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  ` + "`goisam:\"clients\"`" + `
	Invoices *goisam.Store[Invoice] ` + "`goisam:\"invoices\"`" + `
}

type Line struct {
	InvoiceID int64 ` + "`goisam:\"invoice,key:1\"`" + `
	Num       int   ` + "`goisam:\"num,key:2\"`" + `
	Amount    int64 ` + "`goisam:\"amount\"`" + `
}
`

const params = `db *goisam.DB, clients *goisam.Store[Client], invoices *goisam.Store[Invoice], lines *goisam.Store[Line], invoiceID int64, shop *Shop, ctx context.Context`

var imports = []string{
	"context", "encoding/csv", "encoding/json", "errors", "expvar", "fmt", "io", "log", "log/slog", "math", "net/http", "os", "path/filepath",
	"strconv", "strings", "sync", "testing", "time", "github.com/jncss/goisam",
}

// source turns a fragment into a file. If it has functions it goes as it is;
// otherwise, inside one.
func (b block) source() string {
	if strings.HasPrefix(b.code, "package ") {
		return b.code
	}
	var s strings.Builder
	s.WriteString("package p\n")
	for _, i := range imports {
		fmt.Fprintf(&s, "import %q\n", i)
	}
	s.WriteString(prelude)
	if regexp.MustCompile(`(?m)^func `).MatchString(b.code) {
		return s.String() + fmt.Sprintf("//line %s:%d\n", b.page, b.line+1) + b.code
	}
	fmt.Fprintf(&s, "func _(%s) error {\n{\n//line %s:%d\n%s}\npanic(0)\n}\n", params, b.page, b.line+1, b.code)
	return s.String()
}

func TestSnippetsCompile(t *testing.T) {
	fset := token.NewFileSet()
	build.Default.CgoEnabled = false // to read net/http without a C compiler
	imp := importer.ForCompiler(fset, "source", nil)
	n := 0
	for _, page := range pages(t) {
		for _, b := range blocks(t, page) {
			if b.lang != "go" {
				continue
			}
			n++
			if out, err := format.Source([]byte(b.code)); err == nil && string(out) != b.code {
				t.Errorf("%s:%d: it is not formatted:\n%s", b.page, b.line, out)
			}
			f, err := parser.ParseFile(fset, fmt.Sprint(b.page, ":", b.line), b.source(), parser.SkipObjectResolution)
			if err != nil {
				t.Errorf("%s:%d: %v", b.page, b.line, err)
				continue
			}
			conf := types.Config{Importer: imp, Error: func(err error) {
				if !strings.Contains(err.Error(), "and not used") { // variables and imports
					t.Errorf("%s:%d: %v", b.page, b.line, err)
				}
			}}
			conf.Check("p", fset, []*ast.File{f}, nil)
		}
	}
	if n < 50*len(languages) {
		t.Fatalf("only %d fragments were found", n)
	}
}

// The complete programs are run, and they must write what the guide says. Those
// of the other languages are the same: TestLanguagesMatch checks it.
func TestProgramsRun(t *testing.T) {
	n := 0
	for _, page := range translated(t, languages[0]) {
		bs := blocks(t, page)
		for i, b := range bs {
			if b.lang != "go" || !strings.HasPrefix(b.code, "package main") {
				continue
			}
			n++
			if i+1 == len(bs) || bs[i+1].lang != "text" {
				t.Errorf("%s:%d: the block with its output is missing", page, b.line)
				continue
			}
			file := filepath.Join(t.TempDir(), "main.go")
			if err := os.WriteFile(file, []byte(b.code), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("go", "run", file)
			cmd.Dir = ".." // so that it finds the module
			out, err := cmd.CombinedOutput()
			if got := strings.ReplaceAll(string(out), "\r\n", "\n"); err != nil || got != bs[i+1].code {
				t.Errorf("%s:%d: %v\n%s\nthe guide says:\n%s", page, b.line, err, got, bs[i+1].code)
			}
		}
	}
	if n < 4 {
		t.Fatalf("only %d programs were found", n)
	}
}

// tokens is the code without comments or spaces.
func tokens(code string) []string {
	src := []byte(code)
	file := token.NewFileSet().AddFile("", -1, len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, 0)
	var out []string
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return out
		}
		out = append(out, tok.String()+" "+lit)
	}
}

// The three languages have the same code, except for the comments, and the same
// number of headings, list items and table rows.
func TestLanguagesMatch(t *testing.T) {
	shape := func(page string) string {
		b, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		for _, l := range strings.Split(string(b), "\n") {
			switch {
			case strings.HasPrefix(l, "#"), strings.HasPrefix(l, "```"):
				fmt.Fprintln(&out, strings.Fields(l)[0])
			case strings.HasPrefix(l, "|"):
				fmt.Fprintf(&out, "row of %d\n", strings.Count(l, "|"))
			case strings.HasPrefix(l, "- "):
				out.WriteString("item\n")
			}
		}
		return out.String()
	}
	want := translated(t, languages[0])
	for _, lang := range languages[1:] {
		got := translated(t, lang)
		if len(got) != len(want) {
			t.Fatal(got, want)
		}
		for i, page := range got {
			if name := filepath.Base(want[i]); filepath.Base(page) != name && i < len(want)-2 {
				t.Fatalf("%s should be called %s", page, name)
			}
			if shape(page) != shape(want[i]) {
				t.Errorf("%s does not have the same structure as %s", page, want[i])
			}
			a, b := blocks(t, page), blocks(t, want[i])
			if len(a) != len(b) {
				t.Errorf("%s has %d blocks and %s has %d", page, len(a), want[i], len(b))
				continue
			}
			for j := range a {
				same := a[j].lang == b[j].lang && a[j].code == b[j].code
				if b[j].lang == "go" {
					same = a[j].lang == "go" && slices.Equal(tokens(a[j].code), tokens(b[j].code))
				}
				if !same {
					t.Errorf("%s:%d: it is not the same code as %s:%d", page, a[j].line, want[i], b[j].line)
				}
			}
		}
	}
}

// anchor is how GitHub turns a title into the anchor of a link.
func anchor(title string) string {
	var s strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case r == ' ':
			s.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			s.WriteRune(r)
		}
	}
	return s.String()
}

func TestLinks(t *testing.T) {
	fence := regexp.MustCompile("(?ms)^```.*?^```")
	heading := regexp.MustCompile(`(?m)^#+ (.+)$`)
	link := regexp.MustCompile(`\]\(([^)\s]+)\)`)
	text := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			return ""
		}
		return fence.ReplaceAllString(strings.ReplaceAll(string(b), "\r\n", "\n"), "")
	}
	for _, page := range pages(t) {
		for _, m := range link.FindAllStringSubmatch(text(page), -1) {
			if strings.Contains(m[1], "://") {
				continue
			}
			file, frag, _ := strings.Cut(m[1], "#")
			path := page
			if file != "" {
				path = filepath.Join(filepath.Dir(page), file)
			}
			if _, err := os.Stat(path); err != nil {
				t.Errorf("%s: the link %s leads nowhere", page, m[1])
				continue
			}
			found := frag == ""
			for _, h := range heading.FindAllStringSubmatch(text(path), -1) {
				found = found || anchor(h[1]) == frag
			}
			if !found {
				t.Errorf("%s: %s has no section %q", page, path, frag)
			}
		}
	}
}
