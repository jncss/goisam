package btree

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/jncss/goisam/pager"
)

// Stats resumeix la forma d'un arbre.
type Stats struct {
	Depth         int // nivells (0 = buit)
	LeafPages     int
	InteriorPages int
	OverflowPages int
	Entries       int
	LeafBytes     int // bytes ocupats a les fulles (slots + cel·les)
}

// Check recorre tot l'arbre i en comprova els invariants. Si visit no és nil,
// la crida un cop per pàgina (per detectar pàgines perdudes o compartides).
func (t *Tree) Check(visit func(pager.PageID)) (st Stats, err error) {
	defer catch(&err)
	if t.err != nil {
		return st, t.err
	}
	if t.root == 0 {
		return st, nil
	}
	c := checker{t: t, st: &st, visit: visit, seen: make(map[pager.PageID]bool)}
	return st, c.walk(t.root, 1, nil, nil)
}

type checker struct {
	t     *Tree
	st    *Stats
	visit func(pager.PageID)
	seen  map[pager.PageID]bool
}

func (c *checker) mark(id pager.PageID) {
	if c.seen[id] {
		corrupt("pàgina %d referenciada més d'una vegada", id)
	}
	c.seen[id] = true
	if c.visit != nil {
		c.visit(id)
	}
}

// walk comprova el subarbre de id, amb claus a [lo, hi) (hi nil = sense límit).
func (c *checker) walk(id pager.PageID, depth int, lo, hi []byte) error {
	if depth > maxDepth {
		return errTooDeep()
	}
	c.mark(id)
	n, err := c.t.load(id)
	if err != nil {
		return err
	}
	if err := checkLayout(n); err != nil {
		return fmt.Errorf("%w: pàgina %d: %v", ErrCorrupt, id, err)
	}
	for i := range n.count() {
		k := n.key(i)
		switch {
		case i > 0 && bytes.Compare(n.key(i-1), k) >= 0:
			corrupt("pàgina %d: claus %d i %d desordenades", id, i-1, i)
		case (n.isLeaf() || i > 0) && bytes.Compare(k, lo) < 0,
			hi != nil && bytes.Compare(k, hi) >= 0:
			corrupt("pàgina %d: clau %d fora del rang del seu pare", id, i)
		}
	}
	if n.isLeaf() {
		if c.st.Depth == 0 {
			c.st.Depth = depth
		} else if c.st.Depth != depth {
			corrupt("pàgina %d: fulla a profunditat %d en lloc de %d", id, depth, c.st.Depth)
		}
		c.st.LeafPages++
		c.st.Entries += n.count()
		c.st.LeafBytes += n.size()
		for i := range n.count() {
			b, overflow := n.payload(i)
			if !overflow {
				continue
			}
			err := c.t.walkOverflow(parseOverflowRef(b), func(id pager.PageID, _ []byte) error {
				c.mark(id)
				c.st.OverflowPages++
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	}
	c.st.InteriorPages++
	for i := range n.count() {
		clo, chi := lo, hi
		if i > 0 {
			clo = n.key(i)
		}
		if i+1 < n.count() {
			chi = n.key(i + 1)
		}
		if err := c.walk(n.child(i), depth+1, clo, chi); err != nil {
			return err
		}
	}
	return nil
}

// checkLayout comprova que les cel·les no se solapin i que la capçalera hi
// quadri.
func checkLayout(n node) error {
	type span struct{ off, end int }
	spans := make([]span, n.count())
	live := 0
	for i := range spans {
		off, size := n.cellOffset(i), len(n.cell(i))
		spans[i] = span{off, off + size}
		live += size
	}
	if live != n.live() {
		return fmt.Errorf("hi ha %d bytes vius i la capçalera diu %d", live, n.live())
	}
	slices.SortFunc(spans, func(a, b span) int { return a.off - b.off })
	prev := n.cellStart()
	for _, s := range spans {
		if s.off < prev {
			return fmt.Errorf("cel·les solapades a l'offset %d", s.off)
		}
		prev = s.end
	}
	return nil
}
