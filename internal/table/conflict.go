package table

import (
	"errors"
	"fmt"
	"strings"
)

// ConflictError gives the details of an ErrDuplicate, an ErrNoRef or an
// ErrInUse. It is obtained with errors.As:
//
//	var c *ConflictError
//	if errors.As(err, &c) && c.Index == "email" { ... }
type ConflictError struct {
	Err error // ErrDuplicate, ErrNoRef or ErrInUse

	// Table and Fields tell which fields are involved, with the names of the table.
	// With ErrNoRef and ErrInUse, it is the field that makes the reference.
	Table  string
	Fields []string

	// Values are the values of those fields, as they are stored. It is nil if the
	// error is not about any record, as in DropTable.
	Values []any

	// Index is the unique index, with ErrDuplicate. "" means the primary key.
	Index string

	// Ref is the table the field refers to, with ErrNoRef and ErrInUse.
	Ref string
}

func (c *ConflictError) Unwrap() error { return c.Err }

func (c *ConflictError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v: ", c.Err)
	if errors.Is(c.Err, ErrDuplicate) {
		if c.Index == "" {
			b.WriteString("the primary key")
		} else {
			fmt.Fprintf(&b, "index %q", c.Index)
		}
		fmt.Fprintf(&b, " of %q", c.Table)
	} else {
		fmt.Fprintf(&b, "field %q of %q, which refers to %q", strings.Join(c.Fields, ", "), c.Table, c.Ref)
	}
	if c.Values != nil {
		b.WriteString(", with value ")
		for i, v := range c.Values {
			if i > 0 {
				b.WriteString(", ")
			}
			// A string or some bytes can be very long.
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

// duplicate is the ErrDuplicate of row in an index, or in the primary key
// (nil).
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

// conflict is the error of a reference of t. v is never nil if it is about a
// record.
func (t *Table) conflict(err error, r ref, v any) error {
	c := &ConflictError{Err: err, Table: t.meta.Name, Fields: []string{r.name}, Ref: r.to}
	if v != nil {
		c.Values = []any{v}
	}
	return c
}
