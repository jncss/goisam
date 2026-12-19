// L'ordre goisam comprova, bolca i compacta fitxers goisam.
//
//	goisam check fitxer           comprova que el fitxer sigui correcte
//	goisam dump fitxer [taula]    bolca les taules en JSON, un objecte per línia
//	goisam compact fitxer nou     copia el fitxer a un de nou sense espai lliure
package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"unicode/utf8"

	"github.com/jncss/goisam"
)

const usage = `Ús:
  goisam check fitxer           comprova que el fitxer sigui correcte
  goisam dump fitxer [taula]    bolca les taules en JSON, un objecte per línia
  goisam compact fitxer nou     copia el fitxer a un de nou sense espai lliure

dump escriu, per a cada taula, una línia {"taula": ..., "definicio": ...} i
després una línia per registre. Els camps bytes van en base64. Els textos que no
són UTF-8 es bolquen com a {"base64": ...}, i NaN i els infinits com a text.

compact no toca el fitxer original, i comprova el nou abans d'acabar.
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	var f func(db *goisam.DB) error
	out := bufio.NewWriter(stdout)
	switch {
	case len(args) == 2 && args[0] == "check":
		f = func(db *goisam.DB) error { return check(db, out) }
	case (len(args) == 2 || len(args) == 3) && args[0] == "dump":
		f = func(db *goisam.DB) error { return dump(db, out, args[2:]) }
	case len(args) == 3 && args[0] == "compact":
		f = func(db *goisam.DB) error { return compact(db, out, args[2]) }
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
	db, err := goisam.Open(args[1], &goisam.Options{MustExist: true})
	if err == nil {
		err = f(db)
		if e := out.Flush(); err == nil {
			err = e
		}
		db.Close()
	}
	if err != nil {
		fmt.Fprintln(stderr, "goisam:", err)
		return 1
	}
	return 0
}

func compact(db *goisam.DB, out io.Writer, path string) error {
	if err := db.CopyTo(path); err != nil {
		return err
	}
	// Si l'original tenia un índex que no quadra, la còpia també.
	dst, err := goisam.Open(path, &goisam.Options{MustExist: true})
	if err != nil {
		return err
	}
	defer dst.Close()
	if err := dst.Check(); err != nil {
		return fmt.Errorf("la còpia %s no és correcta: %w", path, err)
	}
	a, b := db.Stats(), dst.Stats()
	fmt.Fprintf(out, "correcte: de %d a %d pàgines de %d bytes\n", a.NumPages, b.NumPages, b.PageSize)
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
		fmt.Fprintf(out, "correcte: %d taules, %d pàgines de %d bytes (%d lliures)\n",
			len(names), st.NumPages, st.PageSize, st.FreePages+st.PendingPages)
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
				return fmt.Errorf("taula %q: %w", name, err)
			}
		}
		return nil
	})
}

type (
	jsonHeader struct {
		Taula     string  `json:"taula"`
		Definicio jsonDef `json:"definicio"`
	}
	jsonDef struct {
		Camps  []jsonField `json:"camps"`
		Clau   []jsonKey   `json:"clau"`
		Indexs []jsonIndex `json:"indexs,omitempty"`
	}
	jsonField struct {
		Nom      string `json:"nom"`
		Tipus    string `json:"tipus"`
		Nullable bool   `json:"nullable,omitempty"`
		Serial   bool   `json:"serial,omitempty"`
		Default  any    `json:"default,omitempty"`
	}
	jsonKey struct {
		Camp string `json:"camp"`
		Desc bool   `json:"desc,omitempty"`
	}
	jsonIndex struct {
		Nom   string    `json:"nom"`
		Camps []jsonKey `json:"camps"`
		Unic  bool      `json:"unic,omitempty"`
	}
)

func dumpTable(tx *goisam.Tx, out *bufio.Writer, name string) error {
	t, err := tx.Table(name)
	if err != nil {
		return err
	}
	d, err := t.Def()
	if err != nil {
		return err
	}
	keys := func(in []goisam.KeyField) (out []jsonKey) {
		for _, k := range in {
			out = append(out, jsonKey{k.Name, k.Desc})
		}
		return out
	}
	h := jsonHeader{Taula: name, Definicio: jsonDef{Clau: keys(d.Key)}}
	labels := make([][]byte, len(d.Fields)) // noms ja codificats
	for i, f := range d.Fields {
		h.Definicio.Camps = append(h.Definicio.Camps, jsonField{f.Name, f.Kind.String(), f.Nullable, f.Serial, jsonValue(f.Default)})
		if labels[i], err = json.Marshal(f.Name); err != nil {
			return err
		}
	}
	for _, ix := range d.Indexes {
		h.Definicio.Indexs = append(h.Definicio.Indexs, jsonIndex{ix.Name, keys(ix.Fields), ix.Unique})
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
		// A mà i no amb un map, per conservar l'ordre dels camps.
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
		// Un error d'escriptura queda al bufio.Writer i surt aquí.
		if _, err := out.WriteString("}\n"); err != nil {
			return err
		}
	}
	return c.Err()
}

// jsonValue adapta els valors que JSON no pot representar.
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
