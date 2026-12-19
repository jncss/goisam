package pager

import (
	"container/list"
	"sync"
)

// cache és una cache LRU de pàgines immutables.
type cache struct {
	mu  sync.Mutex
	cap int
	ll  *list.List // davant = més recent
	m   map[PageID]*list.Element
}

type cacheEntry struct {
	id  PageID
	buf []byte
}

func newCache(capacity int) *cache {
	return &cache{cap: capacity, ll: list.New(), m: make(map[PageID]*list.Element)}
}

func (c *cache) get(id PageID) ([]byte, bool) {
	if c.cap == 0 {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[id]; ok {
		c.ll.MoveToFront(e)
		return e.Value.(*cacheEntry).buf, true
	}
	return nil, false
}

func (c *cache) put(id PageID, buf []byte) {
	if c.cap == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[id]; ok {
		e.Value.(*cacheEntry).buf = buf
		c.ll.MoveToFront(e)
		return
	}
	c.m[id] = c.ll.PushFront(&cacheEntry{id: id, buf: buf})
	for c.ll.Len() > c.cap {
		last := c.ll.Back()
		c.ll.Remove(last)
		delete(c.m, last.Value.(*cacheEntry).id)
	}
}

func (c *cache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	clear(c.m)
}

func (c *cache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}
