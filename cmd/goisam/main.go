// L'ordre goisam ensenya, comprova, bolca, carrega, compacta i copia fitxers goisam.
//
//	goisam show fitxer [taula]    ensenya les taules, o els registres d'una
//	goisam check fitxer           comprova que el fitxer sigui correcte
//	goisam dump fitxer [taula]    bolca les taules en JSON, un objecte per línia
//	goisam load fitxer [entrada]  carrega el que ha escrit dump
//	goisam compact fitxer nou     copia el fitxer a un de nou sense espai lliure
//	goisam backup fitxer carpeta [n]  en fa una còpia de seguretat a la carpeta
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
	"unicode/utf8"

	"github.com/jncss/goisam"
	"github.com/jncss/goisam/pager"
)

const usage = `Ús:
  goisam show [opcions] fitxer [taula [condició...]]
                                ensenya les taules, o els registres d'una
  goisam check fitxer           comprova que el fitxer sigui correcte
  goisam dump fitxer [taula]    bolca les taules en JSON, un objecte per línia
  goisam load fitxer [entrada]  carrega el que ha escrit dump
  goisam compact fitxer nou     copia el fitxer a un de nou sense espai lliure
  goisam backup fitxer carpeta [n]
                                en fa una còpia de seguretat a la carpeta

show sense taula diu quins camps, índexs i registres té cada una. Amb taula, n'ensenya
els registres en columnes. Les condicions, que s'han de complir totes, són:
  camp=valor   és exactament aquest valor (NULL si no en té)
  camp~text    conté aquest text, sense mirar majúscules ni accents
Amb la clau primària sencera, ensenya el registre complet, sense escurçar res. Opcions:
  -n 20        quants registres, com a màxim (0 = tots)
  -i índex     en l'ordre d'aquest índex
  -r           començant pel final
  -t camp,...  camps int64 que són dates (time.Time), en UTC

dump escriu, per a cada taula, una línia {"taula": ..., "definicio": ...} i
després una línia per registre. Els camps bytes van en base64. Els textos que no
són UTF-8 es bolquen com a {"base64": ...}, i NaN i els infinits com a text.

load llegeix aquest format, d'un fitxer o de l'entrada estàndard. Crea el fitxer
i les taules que no existeixin. Si una taula ja hi és, ha de tenir la mateixa
definició, i s'hi afegeixen els registres. Si hi ha cap error, no es carrega res.
Un camp que no surt en un registre queda a NULL o, si és serial, pren el valor
següent.

compact no toca el fitxer original, i comprova el nou abans d'acabar.

backup posa la data al nom de la còpia i la comprova. La carpeta ha d'existir. Amb
n, conserva les n còpies més noves d'aquest fitxer i esborra les altres. Si un
programa té el fitxer obert, només es pot fer si l'obre en mode compartit.
`

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var f func(db *goisam.DB) error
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
	case len(args) == 3 && args[0] == "compact":
		f = func(db *goisam.DB) error { return compact(db, out, args[2]) }
	case (len(args) == 3 || len(args) == 4) && args[0] == "backup":
		keep := 0
		if len(args) == 4 {
			var err error
			if keep, err = strconv.Atoi(args[3]); err != nil || keep < 1 {
				fmt.Fprintf(stderr, "goisam: %q no és un nombre de còpies vàlid\n", args[3])
				return 2
			}
		}
		f = func(db *goisam.DB) error { return backup(db, out, args[2], keep) }
	case (len(args) == 2 || len(args) == 3) && args[0] == "load":
		if err := runLoad(args[1:], stdin, stdout); err != nil {
			return explain(stderr, err)
		}
		return 0
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
	db, err := open(path, true)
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

// explain escriu l'error i retorna el codi de sortida.
func explain(stderr io.Writer, err error) int {
	fmt.Fprintln(stderr, "goisam:", err)
	if errors.Is(err, goisam.ErrLocked) {
		fmt.Fprintln(stderr, "Per fer-ho amb el programa en marxa, ha d'obrir el fitxer amb Options.Shared. Per a les còpies, també pot cridar ell mateix DB.Backup.")
	}
	return 1
}

// open obre el fitxer. Si algun programa el fa servir en mode compartit, hi ha el
// fitxer de lectors i s'obre igual, per no destorbar-lo.
func open(path string, mustExist bool) (*goisam.DB, error) {
	_, err := os.Stat(path + pager.ReadersSuffix)
	return goisam.Open(path, &goisam.Options{MustExist: mustExist, Shared: err == nil})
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
	path, err := db.Backup(dir, keep)
	if path != "" {
		fmt.Fprintln(out, "correcte:", path)
	}
	return err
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

		// UltimSerial és l'últim valor assignat, que pot ser més gran que
		// el de cap registre.
		UltimSerial int64 `json:"ultim_serial,omitempty"`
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
		Ref      string `json:"ref,omitempty"`
		Cascade  bool   `json:"cascade,omitempty"`
		Default  any    `json:"default,omitempty"`
	}
	jsonKey struct {
		Camp string `json:"camp"`
		Desc bool   `json:"desc,omitempty"`
		Text bool   `json:"text,omitempty"`
	}
	jsonIndex struct {
		Nom   string    `json:"nom"`
		Camps []jsonKey `json:"camps"`
		Unic  bool      `json:"unic,omitempty"`
	}
)

func newHeader(d goisam.Def) jsonHeader {
	keys := func(in []goisam.KeyField) (out []jsonKey) {
		for _, k := range in {
			out = append(out, jsonKey{k.Name, k.Desc, k.Text})
		}
		return out
	}
	h := jsonHeader{Taula: d.Name, Definicio: jsonDef{Clau: keys(d.Key)}}
	for _, f := range d.Fields {
		h.Definicio.Camps = append(h.Definicio.Camps, jsonField{f.Name, f.Kind.String(), f.Nullable, f.Serial, f.Ref, f.Cascade, jsonValue(f.Default)})
	}
	for _, ix := range d.Indexes {
		h.Definicio.Indexs = append(h.Definicio.Indexs, jsonIndex{ix.Name, keys(ix.Fields), ix.Unique})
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
	h.UltimSerial = t.LastSerial()
	labels := make([][]byte, len(d.Fields)) // noms ja codificats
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
