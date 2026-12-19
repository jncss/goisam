// Package docs comprova que la guia no digui mentides: compila tots els fragments
// de codi i executa els programes complets.
package docs

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

func pages(t *testing.T) []string {
	files, err := filepath.Glob("*.md")
	if err != nil || len(files) < 11 {
		t.Fatal(files, err)
	}
	return append(files, "../README.md", "../DISSENY.md", "../examples/botiga/README.md")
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
		t.Fatalf("%s:%d: bloc sense tancar", page, cur.line)
	}
	return out
}

// prelude és el que la guia dona per suposat.
const prelude = `
type Client struct {
	ID     int64     ` + "`goisam:\"id,key,serial\"`" + `
	Nom    string    ` + "`goisam:\"nom,index=ciutat_nom:2\"`" + `
	Ciutat string    ` + "`goisam:\"ciutat,index,index=ciutat_nom:1\"`" + `
	NIF    *string   ` + "`goisam:\"nif,unique\"`" + `
	Edat   int       ` + "`goisam:\"edat\"`" + `
	Alta   time.Time ` + "`goisam:\"alta,index:desc\"`" + `
	Zona   int       ` + "`goisam:\"zona\"`" + `
	Baixa  bool      ` + "`goisam:\"baixa\"`" + `
	Notes  string    ` + "`goisam:\"-\"`" + `
}

type Factura struct {
	ID       int64     ` + "`goisam:\"id,key,serial\"`" + `
	ClientID int64     ` + "`goisam:\"client,index\"`" + `
	Data     time.Time ` + "`goisam:\"data\"`" + `
	Total    int64     ` + "`goisam:\"total\"`" + `
}

type Linia struct {
	FacturaID int64 ` + "`goisam:\"factura,key:1\"`" + `
	Num       int   ` + "`goisam:\"num,key:2\"`" + `
	Import    int64 ` + "`goisam:\"import\"`" + `
}
`

const params = `db *goisam.DB, clients *goisam.Store[Client], factures *goisam.Store[Factura], linies *goisam.Store[Linia], facturaID int64`

var imports = []string{
	"encoding/csv", "encoding/json", "errors", "fmt", "io", "log", "math", "net/http", "os", "path/filepath",
	"strconv", "strings", "sync", "testing", "time", "github.com/jncss/goisam",
}

// source converteix un fragment en un fitxer. Si té funcions va tal com és; si
// no, dins d'una.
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
	build.Default.CgoEnabled = false // per llegir net/http sense compilador de C
	imp := importer.ForCompiler(fset, "source", nil)
	n := 0
	for _, page := range pages(t) {
		for _, b := range blocks(t, page) {
			if b.lang != "go" {
				continue
			}
			n++
			if out, err := format.Source([]byte(b.code)); err == nil && string(out) != b.code {
				t.Errorf("%s:%d: no està formatat:\n%s", b.page, b.line, out)
			}
			f, err := parser.ParseFile(fset, fmt.Sprint(b.page, ":", b.line), b.source(), parser.SkipObjectResolution)
			if err != nil {
				t.Errorf("%s:%d: %v", b.page, b.line, err)
				continue
			}
			conf := types.Config{Importer: imp, Error: func(err error) {
				if !strings.Contains(err.Error(), "and not used") { // variables i imports
					t.Errorf("%s:%d: %v", b.page, b.line, err)
				}
			}}
			conf.Check("p", fset, []*ast.File{f}, nil)
		}
	}
	if n < 50 {
		t.Fatalf("només s'han trobat %d fragments", n)
	}
}

// Els programes complets s'executen, i han d'escriure el que diu la guia.
func TestProgramsRun(t *testing.T) {
	n := 0
	for _, page := range pages(t) {
		bs := blocks(t, page)
		for i, b := range bs {
			if b.lang != "go" || !strings.HasPrefix(b.code, "package main") {
				continue
			}
			n++
			if i+1 == len(bs) || bs[i+1].lang != "text" {
				t.Errorf("%s:%d: falta el bloc amb el que escriu", page, b.line)
				continue
			}
			file := filepath.Join(t.TempDir(), "main.go")
			if err := os.WriteFile(file, []byte(b.code), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("go", "run", file)
			cmd.Dir = ".." // perquè trobi el mòdul
			out, err := cmd.CombinedOutput()
			if got := strings.ReplaceAll(string(out), "\r\n", "\n"); err != nil || got != bs[i+1].code {
				t.Errorf("%s:%d: %v\n%s\nla guia diu:\n%s", page, b.line, err, got, bs[i+1].code)
			}
		}
	}
	if n < 4 {
		t.Fatalf("només s'han trobat %d programes", n)
	}
}

// anchor és com GitHub converteix un títol en l'ancoratge d'un enllaç.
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
				t.Errorf("%s: l'enllaç %s no porta enlloc", page, m[1])
				continue
			}
			found := frag == ""
			for _, h := range heading.FindAllStringSubmatch(text(path), -1) {
				found = found || anchor(h[1]) == frag
			}
			if !found {
				t.Errorf("%s: %s no té l'apartat %q", page, path, frag)
			}
		}
	}
}
