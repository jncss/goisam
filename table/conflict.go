package table

import (
	"errors"
	"fmt"
	"strings"
)

// ConflictError dona els detalls d'un ErrDuplicate, un ErrNoRef o un ErrInUse. S'obté
// amb errors.As:
//
//	var c *ConflictError
//	if errors.As(err, &c) && c.Index == "correu" { ... }
type ConflictError struct {
	Err error // ErrDuplicate, ErrNoRef o ErrInUse

	// Table i Fields diuen quins camps hi tenen a veure, amb els noms de la taula.
	// Amb ErrNoRef i ErrInUse, és el camp que fa la referència.
	Table  string
	Fields []string

	// Values són els valors d'aquests camps, tal com es desen. És nil si l'error
	// no és de cap registre, com a DropTable.
	Values []any

	// Index és l'índex únic, amb ErrDuplicate. "" vol dir la clau primària.
	Index string

	// Ref és la taula a què fa referència el camp, amb ErrNoRef i ErrInUse.
	Ref string
}

func (c *ConflictError) Unwrap() error { return c.Err }

func (c *ConflictError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v: ", c.Err)
	if errors.Is(c.Err, ErrDuplicate) {
		if c.Index == "" {
			b.WriteString("la clau primària")
		} else {
			fmt.Fprintf(&b, "l'índex %q", c.Index)
		}
		fmt.Fprintf(&b, " de %q", c.Table)
	} else {
		fmt.Fprintf(&b, "el camp %q de %q, que fa referència a %q", strings.Join(c.Fields, ", "), c.Table, c.Ref)
	}
	if c.Values != nil {
		b.WriteString(", amb el valor ")
		for i, v := range c.Values {
			if i > 0 {
				b.WriteString(", ")
			}
			// Un text o uns bytes poden ser molt llargs.
			switch v := v.(type) {
			case string:
				fmt.Fprintf(&b, "%.100q", v)
			case []byte:
				fmt.Fprintf(&b, "%.50x", v)
			default:
				fmt.Fprint(&b, v)
			}
		}
	}
	return b.String()
}

// duplicate és l'ErrDuplicate de row en un índex, o a la clau primària (nil).
func (t *Table) duplicate(ix *index, row []any) error {
	c := &ConflictError{Err: ErrDuplicate, Table: t.meta.Name}
	k := t.pk
	if ix != nil {
		k, c.Index = ix.cols, ix.name
	}
	for _, p := range k.pos {
		c.Fields = append(c.Fields, t.columns[p])
		c.Values = append(c.Values, row[p])
	}
	return c
}

// conflict és l'error d'una referència de t. v no és mai nil si és d'un registre.
func (t *Table) conflict(err error, r ref, v any) error {
	c := &ConflictError{Err: err, Table: t.meta.Name, Fields: []string{r.name}, Ref: r.to}
	if v != nil {
		c.Values = []any{v}
	}
	return c
}
