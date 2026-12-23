// Package table implements tables with a schema and secondary indexes on top of
// the B+trees of package btree.
//
// The root of the file is the catalog: a B+tree that maps each table name to
// its definition. Each table has a primary B+tree (primary key -> whole record)
// and one per secondary index. The entries of an index are the indexed fields
// followed by the primary key, with an empty value: that way they are always
// unique and, among equal values, they are sorted by primary key.
//
// The indexes are maintained in the same transaction as the data. Foreseeable
// errors (duplicates, types, sizes, names) are detected before modifying
// anything and the transaction can go on. If some other one happens in the
// middle of a modification, the transaction becomes unusable and Commit
// refuses.
//
// A Tx and everything that comes from it (tables, cursors) belong to a single
// goroutine. To read from several goroutines, each one has to open its own
// transaction.
package table

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jncss/goisam/internal/btree"
	"github.com/jncss/goisam/internal/damage"
	"github.com/jncss/goisam/internal/pager"
)

var (
	ErrCorrupt     = damage.New("goisam: corrupt data")
	ErrReadOnly    = errors.New("goisam: read-only transaction")
	ErrSchema      = errors.New("goisam: invalid definition")
	ErrTableExists = errors.New("goisam: the table already exists")
	ErrNoTable     = errors.New("goisam: the table does not exist")
	ErrIndexExists = errors.New("goisam: the index already exists")
	ErrNoIndex     = errors.New("goisam: the index does not exist")
	ErrBadRow      = errors.New("goisam: invalid record")
	ErrNotFound    = errors.New("goisam: the record does not exist")
	ErrDuplicate   = errors.New("goisam: duplicate value")
	ErrNoSerial    = errors.New("goisam: the table has no Serial field")
	ErrSerialFull  = errors.New("goisam: the values of the Serial field are used up")
	ErrNoRef       = errors.New("goisam: the referenced record does not exist")
	ErrInUse       = errors.New("goisam: there are records that refer to it")
	ErrTxBroken    = errors.New("goisam: the transaction failed halfway and must be discarded")
)

// Tx is a transaction over all the tables of a file.
type Tx struct {
	r      btree.Reader
	w      *pager.WriteTx // nil if it is read-only
	end    func() error   // closes without saving
	cat    *btree.Tree
	tables map[string]*Table   // tables already open
	refs   map[string][]string // for each table, which ones refer to it; nil = not known
	cache  *Cache
	err    error
}

// BeginRead opens a read transaction. It must be closed with Rollback. The
// Cache, if it is not nil, must be the same one in all the transactions of p.
func BeginRead(p *pager.Pager, c *Cache) (*Tx, error) {
	r, err := p.BeginRead()
	if err != nil {
		return nil, err
	}
	return &Tx{r: r, end: r.Close, cat: btree.View(r, r.Root()), tables: map[string]*Table{}, cache: c}, nil
}

// BeginReadContext is BeginRead, and once ctx ends no page can be read any more:
// everything that is done with the transaction stops with ctx.Err().
func BeginReadContext(ctx context.Context, p *pager.Pager, c *Cache) (*Tx, error) {
	tx, err := BeginRead(p, c)
	if err != nil || ctx.Done() == nil {
		return tx, err
	}
	root := tx.cat.Root()
	tx.r = ctxPages{tx.r, ctx}
	tx.cat = btree.View(tx.r, root)
	return tx, nil
}

// ctxPages reads pages until ctx ends.
type ctxPages struct {
	btree.Reader
	ctx context.Context
}

func (r ctxPages) Read(id pager.PageID) ([]byte, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	return r.Reader.Read(id)
}

// BeginWrite opens the write transaction; it waits for the previous one to
// finish. The Cache is like that of BeginRead.
func BeginWrite(p *pager.Pager, c *Cache) (*Tx, error) {
	return BeginWriteContext(context.Background(), p, c)
}

// BeginWriteContext is BeginWrite, but it stops waiting when ctx ends.
func BeginWriteContext(ctx context.Context, p *pager.Pager, c *Cache) (*Tx, error) {
	w, err := p.BeginWriteContext(ctx)
	if err != nil {
		return nil, err
	}
	return &Tx{r: w, w: w, end: w.Rollback, cat: btree.Edit(w, w.Root()), tables: map[string]*Table{}, cache: c}, nil
}

// Rollback closes the transaction and discards the changes.
func (tx *Tx) Rollback() error { return tx.end() }

// Commit saves the changes and closes the transaction. If it returns an error
// the changes have been discarded, and the transaction is closed too.
func (tx *Tx) Commit() error {
	if tx.w == nil {
		return ErrReadOnly
	}
	err := tx.err
	for _, t := range tx.tables {
		if err == nil && t.changed() {
			err = t.save()
		}
	}
	if err == nil {
		err = tx.w.SetRoot(tx.cat.Root())
	}
	if err != nil {
		tx.w.Rollback()
		return err
	}
	return tx.w.Commit()
}

// Writable tells whether it is a write transaction.
func (tx *Tx) Writable() bool { return tx.w != nil }

func (tx *Tx) writable() error {
	if tx.w == nil {
		return ErrReadOnly
	}
	return tx.err
}

// fail marks the transaction as unusable.
func (tx *Tx) fail(err error) error {
	if err != nil && tx.err == nil {
		tx.err = fmt.Errorf("%w: %w", ErrTxBroken, err)
	}
	return err
}

func (tx *Tx) tree(root pager.PageID) *btree.Tree {
	if tx.w != nil {
		return btree.Edit(tx.w, root)
	}
	return btree.View(tx.r, root)
}

// Tables returns the names of the tables, sorted.
func (tx *Tx) Tables() ([]string, error) {
	var names []string
	c := tx.cat.Cursor()
	for ok := c.First(); ok; ok = c.Next() {
		names = append(names, string(c.Key()))
	}
	return names, c.Err()
}

// Table opens a table. Within a Tx it always returns the same *Table.
func (tx *Tx) Table(name string) (*Table, error) {
	if tx.err != nil {
		return nil, tx.err
	}
	if t := tx.tables[name]; t != nil {
		return t, nil
	}
	b, ok, err := tx.cat.Get([]byte(name))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrNoTable, name)
	}
	s := tx.cache.get(name, b)
	if s == nil {
		m, err := unmarshalMeta(b)
		if err != nil {
			return nil, err
		}
		if m.Name != name {
			return nil, fmt.Errorf("%w: table %q is stored as %q", ErrCorrupt, m.Name, name)
		}
		if s, err = newSchema(m); err != nil {
			return nil, err
		}
		tx.cache.put(bytes.Clone(b), s)
	}
	return tx.open(s), nil
}

func (tx *Tx) open(s *schema) *Table {
	m := &s.meta
	t := &Table{tx: tx, primary: tx.tree(m.Root), serial: m.Serial}
	for _, im := range m.Indexes {
		t.indexes = append(t.indexes, &index{tree: tx.tree(im.Root)})
	}
	t.setSchema(s)
	tx.tables[m.Name] = t
	return t
}

// CreateTable creates an empty table.
func (tx *Tx) CreateTable(d Def) (*Table, error) {
	if err := tx.writable(); err != nil {
		return nil, err
	}
	m, err := newMeta(d)
	if err == nil {
		err = m.validate()
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSchema, err)
	}
	if _, ok, err := tx.cat.Get([]byte(d.Name)); err != nil {
		return nil, err
	} else if ok {
		return nil, fmt.Errorf("%w: %q", ErrTableExists, d.Name)
	}
	for _, f := range m.Fields {
		if f.Ref != "" {
			if err := tx.checkTarget(&m, f); err != nil {
				return nil, err
			}
		}
	}
	s, err := newSchema(m)
	if err != nil {
		return nil, err
	}
	t := tx.open(s)
	tx.refs = nil
	return t, t.save()
}

// DropTable drops a table with all its data and indexes. If another one refers
// to it (Field.Ref), it returns ErrInUse.
func (tx *Tx) DropTable(name string) error {
	if err := tx.writable(); err != nil {
		return err
	}
	t, err := tx.Table(name)
	if err != nil {
		return err
	}
	from, err := tx.referers(name)
	if err != nil {
		return err
	}
	for _, o := range from {
		if o != t {
			i := slices.IndexFunc(o.refs, func(r ref) bool { return r.to == name })
			return o.conflict(ErrInUse, o.refs[i], nil)
		}
	}
	if err := t.primary.Drop(); err != nil {
		return tx.fail(err)
	}
	for _, ix := range t.indexes {
		if err := ix.tree.Drop(); err != nil {
			return tx.fail(err)
		}
	}
	if _, err := tx.cat.Delete([]byte(name)); err != nil {
		return tx.fail(err)
	}
	t.dropped = true
	tx.refs = nil
	delete(tx.tables, name)
	return nil
}

// RenameTable changes the name of a table, without touching its data, and
// updates the references (Field.Ref) of the tables that refer to it, including
// its own. The *Table already open stays valid, with the new name.
func (tx *Tx) RenameTable(old, name string) error {
	if err := tx.writable(); err != nil {
		return err
	}
	t, err := tx.Table(old)
	if err != nil {
		return err
	}
	if old == name {
		return nil
	}
	if err := checkName("table", name); err != nil {
		return fmt.Errorf("%w: %w", ErrSchema, err)
	}
	if _, ok, err := tx.cat.Get([]byte(name)); err != nil {
		return err
	} else if ok {
		return fmt.Errorf("%w: %q", ErrTableExists, name)
	}
	from, err := tx.referers(old)
	if err != nil {
		return err
	}
	retarget := func(m *tableMeta) {
		for i := range m.Fields {
			if m.Fields[i].Ref == old {
				m.Fields[i].Ref = name
			}
		}
	}
	// Nothing has been modified yet: from here on, an error leaves the transaction
	// unusable.
	m := t.meta.clone()
	m.Name = name
	retarget(&m)
	if err := t.setMeta(m); err != nil {
		return tx.fail(err)
	}
	if _, err := tx.cat.Delete([]byte(old)); err != nil {
		return tx.fail(err)
	}
	delete(tx.tables, old)
	tx.tables[name] = t
	tx.refs = nil
	if err := t.save(); err != nil {
		return err
	}
	for _, o := range from {
		if o == t {
			continue
		}
		m := o.meta.clone()
		retarget(&m)
		if err := o.setMeta(m); err != nil {
			return tx.fail(err)
		}
		if err := o.save(); err != nil {
			return err
		}
	}
	return nil
}
