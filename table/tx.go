// Package table implementa taules amb esquema i índexs secundaris sobre els
// B+trees del paquet btree.
//
// L'arrel del fitxer és el catàleg: un B+tree que associa cada nom de taula
// amb la seva definició. Cada taula té un B+tree primari (clau primària ->
// registre sencer) i un per índex secundari. Les entrades d'un índex són els
// camps indexats seguits de la clau primària, amb valor buit: així són sempre
// úniques i, entre valors iguals, queden ordenades per clau primària.
//
// Els índexs es mantenen dins la mateixa transacció que les dades. Els errors
// previsibles (duplicats, tipus, mides, noms) es detecten abans de modificar
// res i la transacció pot continuar. Si en falla un altre a mitja modificació,
// la transacció queda inservible i Commit s'hi nega.
//
// Una Tx i tot el que en surt (taules, cursors) són d'una sola goroutine. Per
// llegir des de diverses goroutines, cal obrir una transacció a cadascuna.
package table

import (
	"errors"
	"fmt"
	"slices"

	"github.com/jncss/goisam/btree"
	"github.com/jncss/goisam/pager"
)

var (
	ErrCorrupt     = errors.New("table: dades corruptes")
	ErrReadOnly    = errors.New("table: transacció només de lectura")
	ErrSchema      = errors.New("table: definició incorrecta")
	ErrTableExists = errors.New("table: la taula ja existeix")
	ErrNoTable     = errors.New("table: la taula no existeix")
	ErrIndexExists = errors.New("table: l'índex ja existeix")
	ErrNoIndex     = errors.New("table: l'índex no existeix")
	ErrBadRow      = errors.New("table: registre incorrecte")
	ErrNotFound    = errors.New("table: el registre no existeix")
	ErrDuplicate   = errors.New("table: valor duplicat")
	ErrNoSerial    = errors.New("table: la taula no té cap camp Serial")
	ErrSerialFull  = errors.New("table: s'han exhaurit els valors del camp Serial")
	ErrNoRef       = errors.New("table: el registre a què es fa referència no existeix")
	ErrInUse       = errors.New("table: hi ha registres que hi fan referència")
	ErrTxBroken    = errors.New("table: la transacció ha fallat a mitges i s'ha de descartar")
)

// Tx és una transacció sobre totes les taules d'un fitxer.
type Tx struct {
	r      btree.Reader
	w      *pager.WriteTx // nil si és de lectura
	end    func() error   // tanca sense desar
	cat    *btree.Tree
	tables map[string]*Table   // taules ja obertes
	refs   map[string][]string // de cada taula, quines hi fan referència; nil = no se sap
	err    error
}

// BeginRead obre una transacció de lectura. S'ha de tancar amb Rollback.
func BeginRead(p *pager.Pager) (*Tx, error) {
	r, err := p.BeginRead()
	if err != nil {
		return nil, err
	}
	return &Tx{r: r, end: r.Close, cat: btree.View(r, r.Root()), tables: map[string]*Table{}}, nil
}

// BeginWrite obre la transacció d'escriptura; espera que acabi l'anterior.
func BeginWrite(p *pager.Pager) (*Tx, error) {
	w, err := p.BeginWrite()
	if err != nil {
		return nil, err
	}
	return &Tx{r: w, w: w, end: w.Rollback, cat: btree.Edit(w, w.Root()), tables: map[string]*Table{}}, nil
}

// Rollback tanca la transacció i descarta els canvis.
func (tx *Tx) Rollback() error { return tx.end() }

// Commit desa els canvis i tanca la transacció. Si retorna un error els canvis
// s'han descartat, i la transacció també queda tancada.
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

// Writable indica si la transacció és d'escriptura.
func (tx *Tx) Writable() bool { return tx.w != nil }

func (tx *Tx) writable() error {
	if tx.w == nil {
		return ErrReadOnly
	}
	return tx.err
}

// fail marca la transacció com a inservible.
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

// Tables retorna els noms de les taules, ordenats.
func (tx *Tx) Tables() ([]string, error) {
	var names []string
	c := tx.cat.Cursor()
	for ok := c.First(); ok; ok = c.Next() {
		names = append(names, string(c.Key()))
	}
	return names, c.Err()
}

// Table obre una taula. Dins d'una Tx sempre retorna el mateix *Table.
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
	m, err := unmarshalMeta(b)
	if err != nil {
		return nil, err
	}
	if m.Name != name {
		return nil, fmt.Errorf("%w: la taula %q es desa com a %q", ErrCorrupt, m.Name, name)
	}
	return tx.open(m)
}

func (tx *Tx) open(m tableMeta) (*Table, error) {
	t := &Table{tx: tx, primary: tx.tree(m.Root), serial: m.Serial}
	for _, im := range m.Indexes {
		t.indexes = append(t.indexes, &index{tree: tx.tree(im.Root)})
	}
	if err := t.setMeta(m); err != nil {
		return nil, err
	}
	tx.tables[m.Name] = t
	return t, nil
}

// CreateTable crea una taula buida.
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
	t, err := tx.open(m)
	if err != nil {
		return nil, err
	}
	tx.refs = nil
	return t, t.save()
}

// DropTable esborra una taula amb totes les dades i els índexs. Si una altra hi fa
// referència (Field.Ref), retorna ErrInUse.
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
