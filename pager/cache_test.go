package pager

import "testing"

func TestCacheLRU(t *testing.T) {
	c := newCache(2)
	c.put(1, []byte{1})
	c.put(2, []byte{2})
	if _, ok := c.get(1); !ok { // 1 passa a ser el més recent
		t.Fatal("1 hauria d'estar")
	}
	c.put(3, []byte{3}) // expulsa 2
	if _, ok := c.get(2); ok {
		t.Fatal("2 hauria d'haver estat expulsat")
	}
	if b, ok := c.get(1); !ok || b[0] != 1 {
		t.Fatal("1 hauria d'estar")
	}
	if b, ok := c.get(3); !ok || b[0] != 3 {
		t.Fatal("3 hauria d'estar")
	}
	c.put(1, []byte{9}) // substitueix
	if b, _ := c.get(1); b[0] != 9 || c.len() != 2 {
		t.Fatal("substitució incorrecta")
	}
}

func TestCacheDisabled(t *testing.T) {
	c := newCache(0)
	c.put(1, []byte{1})
	if _, ok := c.get(1); ok || c.len() != 0 {
		t.Fatal("amb capacitat 0 no s'ha de guardar res")
	}
}
