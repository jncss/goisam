package pager

import "testing"

func TestCacheLRU(t *testing.T) {
	c := newCache(2)
	c.put(1, []byte{1})
	c.put(2, []byte{2})
	if _, ok := c.get(1); !ok { // 1 becomes the most recent
		t.Fatal("1 should be there")
	}
	c.put(3, []byte{3}) // evicts 2
	if _, ok := c.get(2); ok {
		t.Fatal("2 should have been evicted")
	}
	if b, ok := c.get(1); !ok || b[0] != 1 {
		t.Fatal("1 should be there")
	}
	if b, ok := c.get(3); !ok || b[0] != 3 {
		t.Fatal("3 should be there")
	}
	c.put(1, []byte{9}) // replaces
	if b, _ := c.get(1); b[0] != 9 || c.len() != 2 {
		t.Fatal("wrong replacement")
	}
}

func TestCacheDisabled(t *testing.T) {
	c := newCache(0)
	c.put(1, []byte{1})
	if _, ok := c.get(1); ok || c.len() != 0 {
		t.Fatal("with capacity 0 nothing must be kept")
	}
}
