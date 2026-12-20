package btree

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/jncss/goisam/internal/pager"
)

// Stats summarizes the shape of a tree.
type Stats struct {
	Depth         int // levels (0 = empty)
	LeafPages     int
	InteriorPages int
	OverflowPages int
	Entries       int
	LeafBytes     int // bytes used in the leaves (slots + cells)
}

// Check walks the whole tree and checks its invariants. If visit is not nil, it
// is called once per page (to detect lost or shared pages).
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
		corrupt("page %d is referenced more than once", id)
	}
	c.seen[id] = true
	if c.visit != nil {
		c.visit(id)
	}
}

// walk checks the subtree of id, with keys in [lo, hi) (nil hi = no limit).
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
		return fmt.Errorf("%w: page %d: %v", ErrCorrupt, id, err)
	}
	for i := range n.count() {
		k := n.key(i)
		switch {
		case i > 0 && bytes.Compare(n.key(i-1), k) >= 0:
			corrupt("page %d: keys %d and %d are not sorted", id, i-1, i)
		case (n.isLeaf() || i > 0) && bytes.Compare(k, lo) < 0,
			hi != nil && bytes.Compare(k, hi) >= 0:
			corrupt("page %d: key %d is out of its parent's range", id, i)
		}
	}
	if n.isLeaf() {
		if c.st.Depth == 0 {
			c.st.Depth = depth
		} else if c.st.Depth != depth {
			corrupt("page %d: leaf at depth %d instead of %d", id, depth, c.st.Depth)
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

// checkLayout checks that the cells do not overlap and that the header matches
// them.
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
		return fmt.Errorf("there are %d live bytes and the header says %d", live, n.live())
	}
	slices.SortFunc(spans, func(a, b span) int { return a.off - b.off })
	prev := n.cellStart()
	for _, s := range spans {
		if s.off < prev {
			return fmt.Errorf("overlapping cells at offset %d", s.off)
		}
		prev = s.end
	}
	return nil
}
