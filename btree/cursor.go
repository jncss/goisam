package btree

import "github.com/jncss/goisam/pager"

// Cursor recorre un arbre en ordre de clau. Ús habitual:
//
//	c := t.Cursor()
//	for ok := c.Seek(inici); ok; ok = c.Next() {
//		v, err := c.Value()
//		... c.Key(), v ...
//	}
//	if err := c.Err(); err != nil { ... }
//
// Es pot modificar l'arbre a mig recorregut (també esborrar l'entrada actual):
// Next i Prev continuen des de l'última clau visitada.
type Cursor struct {
	t    *Tree
	path []step // buit = sense posició
	key  []byte
	mods uint64
	err  error
}

// Cursor crea un cursor sense posicionar.
func (t *Tree) Cursor() *Cursor { return &Cursor{t: t} }

// Valid indica si el cursor és sobre una entrada.
func (c *Cursor) Valid() bool { return len(c.path) > 0 }

// Err retorna l'error de l'última operació. Arribar al final no és un error.
func (c *Cursor) Err() error { return c.err }

// Key retorna la clau actual, o nil si no és vàlid. No s'ha de modificar, i en
// un arbre d'Edit només val fins que el cursor es mou.
func (c *Cursor) Key() []byte { return c.key }

// Value llegeix el valor actual (nil si el cursor no és vàlid). Els valors
// grans es llegeixen de les pàgines d'overflow a cada crida; si no es crida, no
// costen res. Si l'arbre ha canviat retorna el valor nou, o ErrDeleted si
// l'entrada ja no hi és. No s'ha de modificar, i en un arbre d'Edit només val
// fins a la següent modificació.
func (c *Cursor) Value() (val []byte, err error) {
	if !c.Valid() {
		return nil, nil
	}
	if c.mods != c.t.mods {
		v, ok, err := c.t.Get(c.key)
		if err == nil && !ok {
			err = ErrDeleted
		}
		return v, err
	}
	defer catch(&err)
	leaf := c.path[len(c.path)-1]
	return c.t.value(leaf.n, leaf.idx)
}

// First va a la primera entrada.
func (c *Cursor) First() bool {
	return c.move(func() error { return c.descend(c.t.root, +1) })
}

// Last va a l'última entrada.
func (c *Cursor) Last() bool {
	return c.move(func() error { return c.descend(c.t.root, -1) })
}

// Seek va a la primera entrada amb clau >= key.
func (c *Cursor) Seek(key []byte) bool {
	return c.move(func() error {
		_, err := c.seekGE(key)
		return err
	})
}

// SeekLT va a l'última entrada amb clau < key. És el punt de partida per
// recórrer enrere un rang [inici, key).
func (c *Cursor) SeekLT(key []byte) bool {
	return c.move(func() error { return c.seekLT(key) })
}

// Next avança a l'entrada següent. Si el cursor no és vàlid, retorna false.
func (c *Cursor) Next() bool {
	if !c.Valid() {
		return false
	}
	return c.move(func() error {
		if c.mods != c.t.mods {
			// Si la clau ja no hi és, seekGE ja ha anat a la següent.
			if exact, err := c.seekGE(c.key); err != nil || !exact {
				return err
			}
		}
		return c.advance(+1)
	})
}

// Prev recula a l'entrada anterior. Si el cursor no és vàlid, retorna false.
func (c *Cursor) Prev() bool {
	if !c.Valid() {
		return false
	}
	return c.move(func() error {
		if c.mods != c.t.mods {
			return c.seekLT(c.key)
		}
		return c.advance(-1)
	})
}

// move executa un desplaçament i deixa el cursor en un estat coherent.
func (c *Cursor) move(f func() error) bool {
	c.err = c.t.err
	if c.err == nil {
		c.err = c.try(f)
	}
	if c.err != nil {
		c.path = c.path[:0]
	}
	if len(c.path) == 0 {
		c.key = nil
		return false
	}
	c.mods = c.t.mods
	return true
}

func (c *Cursor) try(f func() error) (err error) {
	defer catch(&err)
	if err := f(); err != nil || len(c.path) == 0 {
		return err
	}
	leaf := c.path[len(c.path)-1]
	k := leaf.n.key(leaf.idx)
	if c.t.w != nil {
		// La pàgina pot canviar in-place: cal una còpia per saber on érem.
		k = append(c.key[:0], k...)
	}
	c.key = k
	return nil
}

func (c *Cursor) seekGE(key []byte) (exact bool, err error) {
	c.path = c.path[:0]
	if c.t.root == 0 {
		return false, nil
	}
	path, exact, err := c.t.find(c.path, key)
	if err != nil {
		return false, err
	}
	c.path = path
	leaf := &path[len(path)-1]
	if leaf.idx == leaf.n.count() {
		leaf.idx--
		return false, c.advance(+1)
	}
	return exact, nil
}

func (c *Cursor) seekLT(key []byte) error {
	c.path = c.path[:0]
	if c.t.root == 0 {
		return nil
	}
	path, _, err := c.t.find(c.path, key)
	if err != nil {
		return err
	}
	c.path = path
	return c.advance(-1)
}

// advance mou el cursor una entrada en el sentit dir (+1 o -1). Si no n'hi ha
// més, el camí queda buit.
func (c *Cursor) advance(dir int) error {
	for l := len(c.path) - 1; l >= 0; l-- {
		s := &c.path[l]
		i := s.idx + dir
		if i < 0 || i >= s.n.count() {
			continue
		}
		s.idx = i
		c.path = c.path[:l+1]
		if s.n.isLeaf() {
			return nil
		}
		return c.push(s.n.child(i), dir)
	}
	c.path = c.path[:0]
	return nil
}

// descend posiciona el cursor a la primera (+1) o l'última (-1) entrada.
func (c *Cursor) descend(root pager.PageID, dir int) error {
	c.path = c.path[:0]
	if root == 0 {
		return nil
	}
	return c.push(root, dir)
}

// push baixa des de id fins a una fulla per l'extrem que toca.
func (c *Cursor) push(id pager.PageID, dir int) error {
	for len(c.path) < maxDepth {
		n, err := c.t.load(id)
		if err != nil {
			return err
		}
		i := 0
		if dir < 0 {
			i = n.count() - 1
		}
		c.path = append(c.path, step{id, n, i})
		if n.isLeaf() {
			return nil
		}
		id = n.child(i)
	}
	return errTooDeep()
}
