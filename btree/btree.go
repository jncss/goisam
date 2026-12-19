// Package btree implementa un B+tree copy-on-write sobre les transaccions del
// paquet pager. Les claus són bytes opacs ordenats amb bytes.Compare
// (normalment generades per keyenc) i són úniques.
//
// Un Tree no desa enlloc la seva arrel: després de modificar-lo, el cridant ha
// de guardar Root() (per exemple amb WriteTx.SetRoot, o dins d'un catàleg).
// Així en un mateix fitxer hi poden conviure molts arbres.
//
// # Format de pàgina (little-endian)
//
//	0  crc32c     u32   del pager
//	4  kind       u8    1 = fulla, 2 = interior (3 = overflow, vegeu overflow.go)
//	5  reservat   u8
//	6  count      u16   nombre de cel·les
//	8  cellStart  u32   inici de la zona de cel·les
//	12 live       u32   bytes de cel·les vives (la resta és fragmentació)
//	16 slots      u16 * count   offset de cada cel·la, en ordre de clau
//	   ... espai lliure ...
//	   cel·les, que creixen des del final de la pàgina cap al principi
//
// Cel·la de fulla:     klen u16, vlen u16, clau, valor
// Cel·la interior:     fill u64, klen u16, clau separadora
//
// Si clau + valor passen de MaxInline, el bit alt de vlen és 1 i en lloc del
// valor hi ha una referència (longitud total u32, primera pàgina u64) a una
// cadena de pàgines d'overflow.
//
// En un node interior el fill i conté les claus k amb sep(i) <= k < sep(i+1).
// El primer separador és sempre buit i vol dir -infinit. Els separadors són el
// prefix més curt que distingeix els dos costats, no claus senceres.
//
// # Invariants
//
// Totes les fulles són a la mateixa profunditat, una fulla té com a mínim una
// cel·la i un node interior com a mínim dos fills. Un arbre buit té arrel 0.
// No hi ha punters entre fulles germanes: amb copy-on-write, modificar una
// fulla obligaria a copiar-les totes.
package btree

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"github.com/jncss/goisam/keyenc"
	"github.com/jncss/goisam/pager"
)

var (
	ErrCorrupt       = errors.New("btree: arbre corrupte")
	ErrReadOnly      = errors.New("btree: arbre obert només per a lectura")
	ErrKeyTooLarge   = keyenc.ErrKeyTooLarge // el mateix, per comprovar-ne només un
	ErrValueTooLarge = errors.New("btree: valor massa llarg")
	ErrDeleted       = errors.New("btree: l'entrada del cursor s'ha esborrat")
)

// MaxValue és la longitud màxima d'un valor.
const MaxValue = 16 << 20

// maxDepth és molt superior a qualsevol profunditat real; talla els cicles
// d'un fitxer corrupte.
const maxDepth = 64

// Reader és el que cal per llegir un arbre. L'implementen *pager.ReadTx i
// *pager.WriteTx.
type Reader interface {
	Read(id pager.PageID) ([]byte, error)
	PageSize() int
}

// Writer és el que cal per modificar un arbre. L'implementa *pager.WriteTx.
type Writer interface {
	Reader
	Alloc() (pager.PageID, []byte, error)
	Free(id pager.PageID) error
	IsDirty(id pager.PageID) bool
	Spill() error
}

// MaxKey és la clau més llarga admesa amb aquesta mida de pàgina:
// keyenc.MaxKeySize, o un quart de pàgina si és menys.
func MaxKey(pageSize int) int { return min(keyenc.MaxKeySize, pageSize/4) }

// MaxInline és la mida màxima de clau + valor dins d'una fulla; si és més, el
// valor va a pàgines d'overflow. És un quart de pàgina més un marge perquè fins
// i tot la clau més llarga hi càpiga amb una referència d'overflow.
func MaxInline(pageSize int) int { return pageSize/4 + 32 }

// Tree és una vista d'un arbre dins d'una transacció, i només és vàlid mentre
// aquesta és oberta. Un Tree de View el poden fer servir diverses goroutines
// alhora (cadascuna amb els seus cursors); un d'Edit, no.
type Tree struct {
	r    Reader
	w    Writer // nil si és només de lectura
	root pager.PageID

	mods     uint64 // modificacions fetes; els cursors hi detecten canvis
	mutating bool
	err      error // error a mitja modificació: l'arbre ja no és fiable
	scratch  []byte
	cellBuf  []byte
}

// View obre l'arbre amb aquesta arrel per llegir-lo (0 = arbre buit).
func View(r Reader, root pager.PageID) *Tree { return &Tree{r: r, root: root} }

// Edit obre l'arbre amb aquesta arrel per modificar-lo (0 = arbre buit).
func Edit(w Writer, root pager.PageID) *Tree {
	return &Tree{r: w, w: w, root: root, scratch: make([]byte, w.PageSize())}
}

// Root és l'arrel actual. Canvia amb les modificacions.
func (t *Tree) Root() pager.PageID { return t.root }

func (t *Tree) load(id pager.PageID) (node, error) {
	b, err := t.r.Read(id)
	if err != nil {
		return nil, err
	}
	n := node(b)
	n.validate(id)
	return n, nil
}

// Get retorna el valor de key i si existeix. No s'ha de modificar; en un
// arbre d'Edit només és vàlid fins a la següent modificació.
func (t *Tree) Get(key []byte) (val []byte, ok bool, err error) {
	defer catch(&err)
	if t.err != nil {
		return nil, false, t.err
	}
	id := t.root
	if id == 0 {
		return nil, false, nil
	}
	for range maxDepth {
		n, err := t.load(id)
		if err != nil {
			return nil, false, err
		}
		if n.isLeaf() {
			i, exact := n.lowerBound(key)
			if !exact {
				return nil, false, nil
			}
			v, err := t.value(n, i)
			return v, err == nil, err
		}
		id = n.child(n.childIndex(key))
	}
	return nil, false, errTooDeep()
}

func errTooDeep() error { return fmt.Errorf("%w: massa nivells", ErrCorrupt) }

// step és un nivell del camí de l'arrel a una fulla. En un node interior, idx
// és el fill per on s'ha baixat; en una fulla, la posició de la clau.
type step struct {
	id  pager.PageID
	n   node
	idx int
}

// find baixa fins a la fulla que cobreix key. A la fulla, idx és el
// lowerBound (que pot ser count()).
func (t *Tree) find(path []step, key []byte) ([]step, bool, error) {
	id := t.root
	for range maxDepth {
		n, err := t.load(id)
		if err != nil {
			return nil, false, err
		}
		if n.isLeaf() {
			i, exact := n.lowerBound(key)
			return append(path, step{id, n, i}), exact, nil
		}
		i := n.childIndex(key)
		path = append(path, step{id, n, i})
		id = n.child(i)
	}
	return nil, false, errTooDeep()
}

// ---------------------------------------------------------------- escriptura

// begin i end delimiten una modificació. Si falla a mitges, l'arbre queda
// inservible (la transacció s'ha de descartar amb Rollback).
func (t *Tree) begin() {
	t.mods++
	t.mutating = true
}

func (t *Tree) end(err *error) {
	if t.mutating && *err != nil {
		t.err = fmt.Errorf("btree: modificació fallida, cal fer Rollback: %w", *err)
	}
	t.mutating = false
}

// Put insereix key o en substitueix el valor. Copia key i val. Si retorna un
// error que no és de mida, la transacció s'ha de descartar.
func (t *Tree) Put(key, val []byte) (err error) {
	if t.w == nil {
		return ErrReadOnly
	}
	if t.err != nil {
		return t.err
	}
	ps := t.w.PageSize()
	if m := MaxKey(ps); len(key) > m {
		return fmt.Errorf("%w: %d bytes (màxim %d)", ErrKeyTooLarge, len(key), m)
	}
	if len(val) > MaxValue {
		return fmt.Errorf("%w: %d bytes (màxim %d)", ErrValueTooLarge, len(val), MaxValue)
	}
	if err := t.w.Spill(); err != nil { // ara que no hi ha res a mig modificar
		return err
	}
	overflow := len(key)+len(val) > MaxInline(ps)
	defer t.end(&err)
	defer catch(&err)

	// Es copia abans de tocar res: val pot ser àlies d'una pàgina de l'arbre.
	if overflow {
		// La referència s'omple quan se sap que es pot modificar l'arbre.
		t.cellBuf = appendLeafCell(t.cellBuf[:0], key, make([]byte, overflowRefSize))
		le.PutUint16(t.cellBuf[2:], overflowRefSize|overflowBit)
	} else {
		t.cellBuf = appendLeafCell(t.cellBuf[:0], key, val)
	}
	cell := t.cellBuf
	fillRef := func() error {
		if !overflow {
			return nil
		}
		ref, err := t.writeOverflow(val)
		appendOverflowRef(cell[:len(cell)-overflowRefSize], ref)
		return err
	}

	if t.root == 0 {
		t.begin()
		if err := fillRef(); err != nil {
			return err
		}
		id, n, err := t.alloc()
		if err != nil {
			return err
		}
		n.build(kindLeaf, [][]byte{cell})
		t.root = id
		return nil
	}

	path, exact, err := t.find(nil, leafCellKey(cell))
	if err != nil {
		return err
	}
	t.begin()
	// Primer s'escriu el valor nou: val pot ser àlies de l'antic.
	if err := fillRef(); err != nil {
		return err
	}
	if err := t.own(path); err != nil {
		return err
	}
	leaf := &path[len(path)-1]
	if exact {
		if err := t.removeEntry(leaf); err != nil {
			return err
		}
	}
	if !leaf.n.insert(leaf.idx, cell, t.scratch) {
		return t.split(path, leaf.idx, cell)
	}
	if exact {
		return t.rebalance(path) // el valor nou pot ser més curt
	}
	return nil
}

// Delete esborra key i retorna si existia. Si retorna un error, la transacció
// s'ha de descartar.
func (t *Tree) Delete(key []byte) (found bool, err error) {
	if t.w == nil {
		return false, ErrReadOnly
	}
	if t.err != nil {
		return false, t.err
	}
	if t.root == 0 {
		return false, nil
	}
	if err := t.w.Spill(); err != nil {
		return false, err
	}
	defer t.end(&err)
	defer catch(&err)
	path, exact, err := t.find(nil, key)
	if err != nil || !exact {
		return false, err
	}
	t.begin()
	if err := t.own(path); err != nil {
		return false, err
	}
	if err := t.removeEntry(&path[len(path)-1]); err != nil {
		return false, err
	}
	return true, t.rebalance(path)
}

// Drop allibera totes les pàgines de l'arbre i el deixa buit. Si retorna un
// error, la transacció s'ha de descartar.
func (t *Tree) Drop() (err error) {
	if t.w == nil {
		return ErrReadOnly
	}
	if t.err != nil || t.root == 0 {
		return t.err
	}
	defer t.end(&err)
	defer catch(&err)
	t.begin()
	if err := t.drop(t.root, 1); err != nil {
		return err
	}
	t.root = 0
	return nil
}

func (t *Tree) drop(id pager.PageID, depth int) error {
	if depth > maxDepth {
		return errTooDeep()
	}
	n, err := t.load(id)
	if err != nil {
		return err
	}
	for i := range n.count() {
		if !n.isLeaf() {
			err = t.drop(n.child(i), depth+1)
		} else if b, overflow := n.payload(i); overflow {
			err = t.freeOverflow(parseOverflowRef(b))
		}
		if err != nil {
			return err
		}
	}
	return t.w.Free(id)
}

// removeEntry treu l'entrada actual d'una fulla i n'allibera l'overflow.
func (t *Tree) removeEntry(leaf *step) error {
	if b, overflow := leaf.n.payload(leaf.idx); overflow {
		if err := t.freeOverflow(parseOverflowRef(b)); err != nil {
			return err
		}
	}
	leaf.n.remove(leaf.idx)
	return nil
}

func (t *Tree) alloc() (pager.PageID, node, error) {
	id, buf, err := t.w.Alloc()
	return id, node(buf), err
}

// ownPage retorna una versió modificable de la pàgina: ella mateixa si és
// d'aquesta transacció o, si no, una còpia (i allibera l'original).
func (t *Tree) ownPage(id pager.PageID, n node) (pager.PageID, node, error) {
	if t.w.IsDirty(id) {
		return id, n, nil
	}
	nid, nn, err := t.alloc()
	if err != nil {
		return 0, nil, err
	}
	copy(nn, n)
	return nid, nn, t.w.Free(id)
}

// own fa modificables totes les pàgines del camí i n'actualitza els punters.
func (t *Tree) own(path []step) error {
	for l := range path {
		s := &path[l]
		old := s.id
		var err error
		if s.id, s.n, err = t.ownPage(s.id, s.n); err != nil {
			return err
		}
		if s.id == old {
			continue
		}
		if l == 0 {
			t.root = s.id
		} else {
			path[l-1].n.setChild(path[l-1].idx, s.id)
		}
	}
	return nil
}

// split parteix en dos l'últim node del camí, on la cel·la no cap a la
// posició pos, i propaga el separador cap amunt.
func (t *Tree) split(path []step, pos int, cell []byte) error {
	cur := path[len(path)-1]
	parents := path[:len(path)-1]
	old := node(t.scratch)
	copy(old, cur.n)
	cells := slices.Insert(old.cells(nil), pos, cell)

	at := 0
	if pos == old.count() && isRightEdge(parents) {
		// Inserció al final de tot l'arbre: es deixa el node esquerre ple.
		// Amb claus creixents les pàgines queden al 100% i no al 50%.
		at = len(cells) - old.minCount()
	} else {
		at = splitPoint(cells, old.minCount())
	}
	rid, right, err := t.alloc()
	if err != nil {
		return err
	}
	sep := buildPair(old.kind(), cells, at, cur.n, right)
	sepCell := interiorCell(sep, rid)

	if len(parents) == 0 {
		id, root, err := t.alloc()
		if err != nil {
			return err
		}
		root.build(kindInterior, [][]byte{interiorCell(nil, cur.id), sepCell})
		t.root = id
		return nil
	}
	parent := parents[len(parents)-1]
	if !parent.n.insert(parent.idx+1, sepCell, t.scratch) {
		return t.split(parents, parent.idx+1, sepCell)
	}
	return nil
}

func isRightEdge(path []step) bool {
	for _, s := range path {
		if s.idx != s.n.count()-1 {
			return false
		}
	}
	return true
}

// splitPoint tria on partir les cel·les perquè el costat més ple ho sigui tan
// poc com es pugui, amb un mínim de cel·les per costat.
func splitPoint(cells [][]byte, minCount int) int {
	total := 0
	for _, c := range cells {
		total += slotSize + len(c)
	}
	best, bestSize, left := 0, 0, 0
	for i, c := range cells {
		if i >= minCount && len(cells)-i >= minCount {
			if m := max(left, total-left); best == 0 || m < bestSize {
				best, bestSize = i, m
			}
		}
		left += slotSize + len(c)
	}
	if best == 0 {
		corrupt("node amb només %d cel·les i massa ple", len(cells))
	}
	return best
}

// buildPair escriu cells[:at] a left i la resta a right, i retorna el
// separador entre tots dos. Les cel·les no poden ser àlies de left ni right.
func buildPair(kind byte, cells [][]byte, at int, left, right node) []byte {
	var sep []byte
	if kind == kindLeaf {
		sep = shortestSeparator(leafCellKey(cells[at-1]), leafCellKey(cells[at]))
	} else {
		// La primera clau del node dret puja al pare i aquí queda buida.
		sep = cells[at][interiorCellHeader:]
		cells[at] = interiorCell(nil, cellChild(cells[at]))
	}
	left.build(kind, cells[:at])
	right.build(kind, cells[at:])
	return sep
}

// shortestSeparator retorna el prefix més curt s de b amb a < s <= b.
func shortestSeparator(a, b []byte) []byte {
	if bytes.Compare(a, b) >= 0 {
		corrupt("claus desordenades")
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	return b[:i+1]
}

// rebalance arregla l'últim node del camí després de treure'n contingut. Si
// és ocupat menys d'un quart, el fusiona amb un germà si hi cap. Si no hi cap
// es deixa com és (el germà va molt ple), tret que tingui menys cel·les del
// mínim: llavors es reparteix el contingut entre tots dos.
func (t *Tree) rebalance(path []step) error {
	cur := path[len(path)-1]
	parents := path[:len(path)-1]
	if len(parents) == 0 {
		return t.shrinkRoot(cur)
	}
	if cur.n.count() >= cur.n.minCount() && cur.n.size() >= cur.n.capacity()/4 {
		return nil
	}
	parent := parents[len(parents)-1]

	var sib step
	for _, i := range [2]int{parent.idx - 1, parent.idx + 1} {
		if i < 0 || i >= parent.n.count() {
			continue
		}
		id := parent.n.child(i)
		n, err := t.load(id)
		if err != nil {
			return err
		}
		if n.kind() != cur.n.kind() {
			corrupt("pàgines germanes %d i %d de tipus diferent", id, cur.id)
		}
		sib = step{id, n, i}
		left, right, sep := t.order(parent, cur, sib)
		if left.n.size()+right.n.size()+len(sep) <= cur.n.capacity() {
			return t.merge(parents, left, right, sep)
		}
	}
	if cur.n.count() >= cur.n.minCount() {
		return nil
	}
	return t.redistribute(parents, cur, sib)
}

// order retorna cur i el seu germà d'esquerra a dreta, amb idx = posició al
// pare, i el separador que ha de baixar si són nodes interiors.
func (t *Tree) order(parent, cur, sib step) (left, right step, sep []byte) {
	cur.idx = parent.idx
	left, right = cur, sib
	if sib.idx < cur.idx {
		left, right = sib, cur
	}
	if !cur.n.isLeaf() {
		sep = parent.n.key(right.idx)
	}
	return left, right, sep
}

// siblingCells retorna les cel·les de right tal com han de quedar darrere de
// les de left: en un node interior la primera recupera el separador del pare.
func siblingCells(dst [][]byte, right node, sep []byte) [][]byte {
	at := len(dst)
	dst = right.cells(dst)
	if !right.isLeaf() {
		dst[at] = interiorCell(sep, right.child(0))
	}
	return dst
}

// merge passa tot el contingut de right a left i elimina right.
func (t *Tree) merge(parents []step, left, right step, sep []byte) error {
	parent := parents[len(parents)-1]
	id, n, err := t.ownPage(left.id, left.n)
	if err != nil {
		return err
	}
	parent.n.setChild(left.idx, id)
	for _, c := range siblingCells(nil, right.n, sep) {
		if !n.insert(n.count(), c, t.scratch) {
			corrupt("la fusió de les pàgines %d i %d no hi cap", left.id, right.id)
		}
	}
	if err := t.w.Free(right.id); err != nil {
		return err
	}
	parent.n.remove(right.idx)
	return t.rebalance(parents)
}

// redistribute reparteix el contingut de cur i sib a parts iguals.
func (t *Tree) redistribute(parents []step, cur, sib step) error {
	parent := parents[len(parents)-1]
	var err error
	if sib.id, sib.n, err = t.ownPage(sib.id, sib.n); err != nil {
		return err
	}
	parent.n.setChild(sib.idx, sib.id)
	left, right, sep := t.order(parent, cur, sib)
	cells := node(slices.Clone(left.n)).cells(nil)
	cells = siblingCells(cells, slices.Clone(right.n), sep)
	at := splitPoint(cells, left.n.minCount())
	sep = buildPair(left.n.kind(), cells, at, left.n, right.n)

	// El separador nou pot ser més llarg i fer vessar el pare.
	sepCell := interiorCell(sep, right.id)
	parent.n.remove(right.idx)
	if !parent.n.insert(right.idx, sepCell, t.scratch) {
		return t.split(parents, right.idx, sepCell)
	}
	return nil
}

// shrinkRoot treu un nivell si a l'arrel només li queda un fill, i deixa
// l'arbre buit si era una fulla sense cel·les.
func (t *Tree) shrinkRoot(root step) error {
	if root.n.count() >= root.n.minCount() {
		return nil
	}
	if root.n.isLeaf() {
		t.root = 0
	} else {
		t.root = root.n.child(0)
	}
	return t.w.Free(root.id)
}
