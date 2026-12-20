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

func TestCacheShards(t *testing.T) {
	for _, c := range []struct{ cap, shards int }{{0, 1}, {1, 1}, {127, 1}, {128, 2}, {1000, 8}, {DefaultCachePages, 16}, {100_003, 16}} {
		k := newCache(c.cap)
		if len(k.shards) != c.shards {
			t.Errorf("%d pages: %d shards, want %d", c.cap, len(k.shards), c.shards)
		}
		// Consecutive pages fill it completely, and it never goes over.
		for id := range PageID(2*c.cap + 100) {
			k.put(id, []byte{byte(id)})
		}
		if k.len() != c.cap {
			t.Errorf("%d pages: it has %d", c.cap, k.len())
		}
		for id := PageID(c.cap + 100); id < PageID(2*c.cap+100); id++ {
			if b, ok := k.get(id); ok && b[0] != byte(id) {
				t.Fatalf("%d pages: wrong page %d", c.cap, id)
			} else if !ok && c.cap%c.shards == 0 {
				t.Fatalf("%d pages: %d is missing", c.cap, id)
			}
		}
		if k.clear(); k.len() != 0 {
			t.Errorf("%d pages: clear leaves %d", c.cap, k.len())
		}
	}
}
