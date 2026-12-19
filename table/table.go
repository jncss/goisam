package table

import (
	"bytes"
	"fmt"
	"math"
	"slices"

	"github.com/jncss/goisam/btree"
	"github.com/jncss/goisam/keyenc"
	"github.com/jncss/goisam/record"
)

// Table és una taula oberta dins d'una transacció. Un registre és un []any amb
// un valor per camp, en l'ordre de la definició; NULL és nil. S'accepten els
// mateixos tipus que a keyenc.Spec.Encode, i en llegir es retornen els canònics
// (int64, uint64, float64, string, []byte i bool).
type Table struct {
	tx      *Tx
	meta    tableMeta
	primary *btree.Tree
	indexes []*index
	dropped bool
	serial  int64 // últim valor del camp Serial; meta.Serial és el desat

	// Derivats de meta per setMeta. Les posicions són dins d'un registre.
	live     []int // posició a meta.Fields de cada camp viu
	columns  []string
	layout   *record.Layout
	pk       keySpec
	decoders map[uint16]*decoder

	serialPos int // -1 si no n'hi ha
	refs      []ref
}

type index struct {
	name   string
	unique bool
	tree   *btree.Tree
	cols   keySpec
	full   keyenc.Spec // cols seguides de la clau primària
}

// keySpec és una clau formada per camps d'un registre.
type keySpec struct {
	spec keyenc.Spec
	pos  []int
}

func (k keySpec) encode(row []any) ([]byte, error) {
	vals := make([]any, len(k.pos))
	for i, p := range k.pos {
		vals[i] = row[p]
	}
	return k.spec.Encode(nil, vals...)
}

func (k keySpec) hasNull(row []any) bool {
	return slices.ContainsFunc(k.pos, func(p int) bool { return row[p] == nil })
}

// decoder converteix registres d'una versió antiga a l'esquema actual.
type decoder struct {
	layout *record.Layout
	src    []int // per cada camp actual, la posició al layout; -1 = defs
	defs   []any
}

// setMeta adopta una definició vàlida. t.indexes ja ha de tenir tants elements
// com m.Indexes.
func (t *Table) setMeta(m tableMeta) error {
	t.meta = m
	t.live, t.columns, t.refs = nil, nil, nil
	t.serialPos = -1
	pos := make([]int, len(m.Fields)) // posició dins del registre
	for i, f := range m.Fields {
		if f.Dropped == 0 {
			pos[i] = len(t.live)
			if f.Serial {
				t.serialPos = pos[i]
			}
			if f.Ref != "" {
				t.refs = append(t.refs, ref{f.Name, pos[i], f.Ref, f.Cascade})
			}
			t.live = append(t.live, i)
			t.columns = append(t.columns, f.Name)
		}
	}
	key := func(parts []partMeta) (k keySpec) {
		for _, p := range parts {
			f := m.Fields[p.Field]
			k.spec = append(k.spec, keyenc.Field{Name: f.Name, Kind: f.Kind, Desc: p.Desc, Nullable: f.Nullable, Text: p.Text})
			k.pos = append(k.pos, pos[p.Field])
		}
		return k
	}
	t.pk = key(m.Key)
	for i, im := range m.Indexes {
		ix := t.indexes[i]
		ix.name, ix.unique, ix.cols = im.Name, im.Unique, key(im.Parts)
		ix.full = slices.Concat(ix.cols.spec, t.pk.spec)
	}
	t.decoders = map[uint16]*decoder{}
	d, err := t.decoder(m.Version)
	if err != nil {
		return err
	}
	t.layout = d.layout
	return nil
}

func (t *Table) decoder(version uint16) (*decoder, error) {
	if d := t.decoders[version]; d != nil {
		return d, nil
	}
	if version == 0 || version > t.meta.Version {
		return nil, fmt.Errorf("%w: registre amb la versió d'esquema %d", ErrCorrupt, version)
	}
	var types []record.Type
	at := map[int]int{}
	for i, f := range t.meta.Fields {
		if f.inVersion(version) {
			at[i] = len(types)
			types = append(types, record.Type{Name: f.Name, Kind: f.Kind, Nullable: f.Nullable})
		}
	}
	d := &decoder{layout: record.NewLayout(version, types)}
	for _, i := range t.live {
		src, def := -1, any(nil)
		if p, ok := at[i]; ok {
			src = p
		} else {
			var err error
			if def, err = t.meta.Fields[i].defaultValue(); err != nil {
				return nil, err
			}
		}
		d.src, d.defs = append(d.src, src), append(d.defs, def)
	}
	t.decoders[version] = d
	return d, nil
}

func (t *Table) decode(rec []byte) ([]any, error) {
	version, err := record.Version(rec)
	if err != nil {
		return nil, err
	}
	d, err := t.decoder(version)
	if err != nil {
		return nil, err
	}
	row := make([]any, len(d.src))
	for i, src := range d.src {
		if src < 0 {
			row[i] = d.defs[i]
			if b, ok := row[i].([]byte); ok {
				row[i] = bytes.Clone(b)
			}
		} else if row[i], err = d.layout.Get(rec, src); err != nil {
			return nil, err
		}
	}
	return row, nil
}

// Columns retorna els noms dels camps en l'ordre dels registres. No s'ha de
// modificar.
func (t *Table) Columns() []string { return t.columns }

// Def retorna la definició actual.
func (t *Table) Def() (Def, error) { return t.meta.def() }

func (t *Table) usable() error {
	if t.dropped {
		return fmt.Errorf("%w: %q s'ha esborrat", ErrNoTable, t.meta.Name)
	}
	return t.tx.err
}

func (t *Table) writable() error {
	if err := t.tx.writable(); err != nil {
		return err
	}
	return t.usable()
}

// changed indica si cal tornar a desar la definició. El comptador es mira a
// part: si l'arrel ja era d'aquesta transacció, inserir no la canvia.
func (t *Table) changed() bool {
	if t.meta.Root != t.primary.Root() || t.meta.Serial != t.serial {
		return true
	}
	for i, ix := range t.indexes {
		if t.meta.Indexes[i].Root != ix.tree.Root() {
			return true
		}
	}
	return false
}

// save escriu la definició, amb les arrels actuals, al catàleg.
func (t *Table) save() error {
	t.meta.Root, t.meta.Serial = t.primary.Root(), t.serial
	for i, ix := range t.indexes {
		t.meta.Indexes[i].Root = ix.tree.Root()
	}
	b, err := t.meta.marshal()
	if err == nil {
		err = t.tx.cat.Put([]byte(t.meta.Name), b)
	}
	return t.tx.fail(err)
}

// pageKey comprova que una clau hi càpiga amb aquesta mida de pàgina.
func (t *Table) pageKey(key []byte, what string) error {
	if m := btree.MaxKey(t.tx.r.PageSize()); len(key) > m {
		return fmt.Errorf("%w: %s fa %d bytes (màxim %d)", btree.ErrKeyTooLarge, what, len(key), m)
	}
	return nil
}

// encodePK codifica la clau primària d'un registre que es busca.
func (t *Table) encodePK(vals []any) ([]byte, error) {
	if len(vals) != len(t.pk.spec) {
		return nil, fmt.Errorf("%w: la clau primària té %d camps i s'han donat %d valors", ErrBadRow, len(t.pk.spec), len(vals))
	}
	return t.pk.spec.EncodeSearch(nil, vals...)
}

// entry retorna l'entrada d'índex d'un registre i quants bytes en són els
// camps indexats.
func (t *Table) entry(ix *index, row []any, pk []byte) ([]byte, int, error) {
	k, err := ix.cols.encode(row)
	if err != nil {
		return nil, 0, err
	}
	n := len(k)
	k = append(k, pk...)
	return k, n, t.pageKey(k, fmt.Sprintf("l'entrada de l'índex %q", ix.name))
}

// checkUnique comprova que cap altre registre tingui els mateixos valors.
func (t *Table) checkUnique(ix *index, row []any, entry []byte, n int) error {
	if !ix.unique || ix.cols.hasNull(row) {
		return nil
	}
	taken, err := ix.taken(entry, n)
	if taken {
		return t.duplicate(ix, row)
	}
	return err
}

// taken diu si hi ha alguna altra entrada amb els n primers bytes iguals.
func (ix *index) taken(entry []byte, n int) (bool, error) {
	c := ix.tree.Cursor()
	for ok := c.Seek(entry[:n]); ok && bytes.HasPrefix(c.Key(), entry[:n]); ok = c.Next() {
		if !bytes.Equal(c.Key(), entry) {
			return true, nil
		}
	}
	return false, c.Err()
}

// Get retorna el registre amb aquesta clau primària, o ErrNotFound.
func (t *Table) Get(pk ...any) ([]any, error) {
	if err := t.usable(); err != nil {
		return nil, err
	}
	key, err := t.encodePK(pk)
	if err != nil {
		return nil, err
	}
	rec, ok, err := t.primary.Get(key)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotFound
	}
	return t.decode(rec)
}

type writeMode int

const (
	modeInsert writeMode = iota
	modeUpdate
	modeUpsert
)

// Insert afegeix un registre. Retorna ErrDuplicate si la clau primària o la
// d'un índex únic ja hi són.
func (t *Table) Insert(row ...any) error { return t.write(row, modeInsert) }

// InsertSerial és com Insert i retorna el valor que ha quedat al camp Serial.
// Si la taula no en té cap, retorna ErrNoSerial.
func (t *Table) InsertSerial(row ...any) (int64, error) {
	if t.serialPos < 0 {
		return 0, ErrNoSerial
	}
	row, err := t.assignSerial(row)
	if err != nil {
		return 0, err
	}
	if err := t.write(row, modeInsert); err != nil {
		return 0, err
	}
	return serialValue(row[t.serialPos]), nil
}

// assignSerial retorna row amb el valor següent al camp Serial si hi ha nil. El
// comptador no avança fins que el registre s'ha escrit.
func (t *Table) assignSerial(row []any) ([]any, error) {
	p := t.serialPos
	if p < 0 || p >= len(row) || row[p] != nil {
		return row, nil
	}
	if t.serial == math.MaxInt64 {
		return nil, ErrSerialFull
	}
	row = slices.Clone(row) // el slice és del cridant
	row[p] = t.serial + 1
	return row, nil
}

// LastSerial retorna l'últim valor del camp Serial, o 0 si no n'hi ha cap.
func (t *Table) LastSerial() int64 { return t.serial }

// AdvanceSerial fa que la numeració del camp Serial continuï després de n. Si ja
// ha passat de n, no fa res: no torna mai enrere.
func (t *Table) AdvanceSerial(n int64) error {
	if err := t.writable(); err != nil {
		return err
	}
	if t.serialPos < 0 {
		return ErrNoSerial
	}
	t.serial = max(t.serial, n)
	return nil
}

// serialValue converteix un valor que ja s'ha comprovat que és Int64.
func serialValue(v any) int64 {
	n, _ := keyenc.Int64.Normalize(v)
	return n.(int64)
}

// Update substitueix el registre amb la mateixa clau primària, o retorna
// ErrNotFound. Per canviar la clau primària cal esborrar i inserir.
func (t *Table) Update(row ...any) error { return t.write(row, modeUpdate) }

// Upsert insereix el registre o substitueix el que tingui la mateixa clau
// primària. Un nil al camp Serial demana un valor nou, com a Insert.
func (t *Table) Upsert(row ...any) error { return t.write(row, modeUpsert) }

func (t *Table) write(row []any, mode writeMode) error {
	if err := t.writable(); err != nil {
		return err
	}
	if mode != modeUpdate {
		var err error
		if row, err = t.assignSerial(row); err != nil {
			return err
		}
	}
	rec, err := t.layout.Append(nil, row)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrBadRow, err)
	}
	if len(rec) > btree.MaxValue {
		return fmt.Errorf("%w: el registre fa %d bytes (màxim %d)", btree.ErrValueTooLarge, len(rec), btree.MaxValue)
	}
	pk, err := t.pk.encode(row)
	if err == nil {
		err = t.pageKey(pk, "la clau primària")
	}
	if err != nil {
		return err
	}
	oldRec, exists, err := t.primary.Get(pk)
	switch {
	case err != nil:
		return err
	case exists && mode == modeInsert:
		return t.duplicate(nil, row)
	case !exists && mode == modeUpdate:
		return ErrNotFound
	}
	var oldRow []any
	if exists {
		if oldRow, err = t.decode(oldRec); err != nil {
			return err
		}
	}

	// Primer es comprova tot; després es modifica.
	type change struct {
		ix       *index
		old, new []byte
	}
	var changes []change
	for _, ix := range t.indexes {
		ch := change{ix: ix}
		var n int
		if ch.new, n, err = t.entry(ix, row, pk); err != nil {
			return err
		}
		if exists {
			if ch.old, _, err = t.entry(ix, oldRow, pk); err != nil {
				return err
			}
			if bytes.Equal(ch.old, ch.new) {
				continue
			}
		}
		if err := t.checkUnique(ix, row, ch.new, n); err != nil {
			return err
		}
		changes = append(changes, ch)
	}
	for _, r := range t.refs {
		if err := t.checkRef(r, row, pk); err != nil {
			return err
		}
	}

	if err := t.primary.Put(pk, rec); err != nil {
		return t.tx.fail(err)
	}
	for _, ch := range changes {
		if ch.old != nil {
			if err := t.removeEntry(ch.ix, ch.old); err != nil {
				return err
			}
		}
		if err := ch.ix.tree.Put(ch.new, nil); err != nil {
			return t.tx.fail(err)
		}
	}
	if t.serialPos >= 0 {
		t.serial = max(t.serial, serialValue(row[t.serialPos]))
	}
	return nil
}

func (t *Table) removeEntry(ix *index, entry []byte) error {
	found, err := ix.tree.Delete(entry)
	if err == nil && !found {
		err = fmt.Errorf("%w: falta una entrada a l'índex %q", ErrCorrupt, ix.name)
	}
	return t.tx.fail(err)
}

// Delete esborra el registre amb aquesta clau primària, o retorna ErrNotFound.
// També esborra els que hi fan referència amb Field.Cascade, i els que en fan a
// aquests. Si n'hi fa algun altre, retorna ErrInUse i no esborra res.
func (t *Table) Delete(pk ...any) error { return t.DeleteAll(pk) }

// DeleteAll esborra alhora els registres amb aquestes claus primàries, o cap si hi
// ha un error. És com Delete amb cadascun, però poden fer referència els uns als
// altres, en qualsevol ordre.
func (t *Table) DeleteAll(pks ...[]any) error {
	if err := t.writable(); err != nil {
		return err
	}
	list, err := t.closure(pks)
	if err != nil {
		return err
	}
	for _, id := range list {
		if err := id.remove(); err != nil {
			return t.tx.fail(err)
		}
	}
	return nil
}

// remove esborra un registre i les seves entrades d'índex.
func (id recordID) remove() error {
	t, pk := id.t, []byte(id.pk)
	if len(t.indexes) > 0 {
		row, err := id.load()
		if err != nil {
			return err
		}
		for _, ix := range t.indexes {
			entry, _, err := t.entry(ix, row, pk)
			if err != nil {
				return err
			}
			if err := t.removeEntry(ix, entry); err != nil {
				return err
			}
		}
	}
	found, err := t.primary.Delete(pk)
	if err == nil && !found {
		err = id.missing()
	}
	return err
}

// ---------------------------------------------------------------- esquema

func (t *Table) index(name string) int {
	return slices.IndexFunc(t.indexes, func(ix *index) bool { return ix.name == name })
}

// alter valida la definició nova, l'adopta i la desa. Si no és vàlida, la
// taula queda com estava.
func (t *Table) alter(m tableMeta) error {
	if err := m.validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrSchema, err)
	}
	if err := t.setMeta(m); err != nil {
		return t.tx.fail(err)
	}
	t.tx.refs = nil
	return t.save()
}

// AddIndex crea un índex i l'omple amb els registres existents. Si hi ha
// duplicats en un de Unique, retorna ErrDuplicate i la taula queda igual.
func (t *Table) AddIndex(d Index) error {
	if err := t.writable(); err != nil {
		return err
	}
	if t.index(d.Name) >= 0 {
		return fmt.Errorf("%w: %q", ErrIndexExists, d.Name)
	}
	m := t.meta.clone()
	im, err := m.newIndex(d)
	m.Indexes = append(m.Indexes, im)
	if err == nil {
		err = m.validate()
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSchema, err)
	}
	old := t.meta
	ix := &index{tree: t.tx.tree(0)}
	t.indexes = append(t.indexes, ix)
	if err := t.setMeta(m); err != nil {
		return t.tx.fail(err)
	}
	if err := t.fill(ix); err != nil {
		// Es desfà. Si l'arbre ha fallat a mitges Drop ho detecta, i llavors
		// la transacció ja no serveix.
		t.indexes = t.indexes[:len(t.indexes)-1]
		if e := ix.tree.Drop(); e != nil {
			t.tx.fail(e)
		}
		if e := t.setMeta(old); e != nil {
			t.tx.fail(e)
		}
		return err
	}
	return t.save()
}

// fillBatch són els bytes d'entrades que fill ordena en memòria, aproximadament.
var fillBatch = 32 << 20

// fill omple un índex nou. Les entrades surten en l'ordre de la clau primària, que
// a l'índex és qualsevol: posades així, cada una aniria a parar a una altra pàgina.
// Per això s'insereixen ordenades, a trossos.
func (t *Table) fill(ix *index) error {
	type item struct {
		entry []byte
		n     int // bytes que no es poden repetir; 0 = cap
	}
	var batch []item
	size := 0
	flush := func() error {
		slices.SortFunc(batch, func(a, b item) int { return bytes.Compare(a.entry, b.entry) })
		for _, it := range batch {
			if it.n > 0 {
				taken, err := ix.taken(it.entry, it.n)
				if err != nil {
					return err
				}
				if taken {
					row, err := recordID{t, string(it.entry[it.n:])}.load()
					if err != nil {
						return err
					}
					return t.duplicate(ix, row)
				}
			}
			if err := ix.tree.Put(it.entry, nil); err != nil {
				return err
			}
		}
		clear(batch)
		batch, size = batch[:0], 0
		return nil
	}
	c := t.primary.Cursor()
	for ok := c.First(); ok; ok = c.Next() {
		rec, err := c.Value()
		if err != nil {
			return err
		}
		row, err := t.decode(rec)
		if err != nil {
			return err
		}
		entry, n, err := t.entry(ix, row, c.Key())
		if err != nil {
			return err
		}
		if !ix.unique || ix.cols.hasNull(row) {
			n = 0
		}
		batch = append(batch, item{entry, n})
		if size += cap(entry) + 32; size >= fillBatch { // 32: l'item
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := c.Err(); err != nil {
		return err
	}
	return flush()
}

// DropIndex esborra un índex. Si un camp amb Ref el necessita, retorna ErrSchema.
func (t *Table) DropIndex(name string) error {
	if err := t.writable(); err != nil {
		return err
	}
	i := t.index(name)
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrNoIndex, name)
	}
	m := t.meta.clone()
	m.Indexes = slices.Delete(m.Indexes, i, i+1)
	if err := m.validate(); err != nil { // abans de tocar res
		return fmt.Errorf("%w: %w", ErrSchema, err)
	}
	if err := t.indexes[i].tree.Drop(); err != nil {
		return t.tx.fail(err)
	}
	t.indexes = slices.Delete(t.indexes, i, i+1)
	return t.alter(m)
}

// AddField afegeix un camp al final. No reescriu cap registre: els existents
// prenen el valor Default, que és obligatori si el camp no és Nullable.
func (t *Table) AddField(f Field) error {
	if err := t.writable(); err != nil {
		return err
	}
	m := t.meta.clone()
	if err := m.nextVersion(); err != nil {
		return err
	}
	fm, err := newFieldMeta(f, m.Version)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSchema, err)
	}
	m.Fields = append(m.Fields, fm)
	return t.alter(m)
}

// DropField treu un camp que no sigui de cap clau. No reescriu cap registre:
// els bytes antics hi queden fins que el registre es torna a escriure.
func (t *Table) DropField(name string) error {
	if err := t.writable(); err != nil {
		return err
	}
	m := t.meta.clone()
	i := m.field(name)
	if i < 0 {
		return fmt.Errorf("%w: no hi ha cap camp %q", ErrSchema, name)
	}
	if err := m.nextVersion(); err != nil {
		return err
	}
	m.Fields[i].Dropped = m.Version
	return t.alter(m)
}
