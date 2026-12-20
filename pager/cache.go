package pager

import (
	"container/list"
	"sync"
)

// cache is a cache of immutable pages. It is divided into shards, each with its
// own lock: otherwise, the goroutines that read at the same time would spend
// much of their time waiting for each other.
type cache struct {
	cap    int
	shards []shard // a power of 2
}

// A cache with fewer pages than minShard for each shard has fewer shards: with
// too few, some would be evicting pages while others had room left.
const (
	maxShards = 16
	minShard  = 64
)

// shard is an LRU cache with some of the pages.
type shard struct {
	mu  sync.Mutex
	cap int
	ll  *list.List // front = most recent
	m   map[PageID]*list.Element
	_   [32]byte // so that two locks do not share a line of the processor's cache
}

type cacheEntry struct {
	id  PageID
	buf []byte
}

func newCache(capacity int) *cache {
	n := 1
	for n < maxShards && capacity >= 2*n*minShard {
		n *= 2
	}
	c := &cache{cap: capacity, shards: make([]shard, n)}
	for i := range c.shards {
		s := &c.shards[i]
		s.cap = capacity / n
		if i < capacity%n {
			s.cap++
		}
		s.ll, s.m = list.New(), make(map[PageID]*list.Element)
	}
	return c
}

// shard returns the one of a page. Consecutive pages go to different ones.
func (c *cache) shard(id PageID) *shard { return &c.shards[int(id)&(len(c.shards)-1)] }

func (c *cache) get(id PageID) ([]byte, bool) {
	if c.cap == 0 {
		return nil, false
	}
	s := c.shard(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.m[id]; ok {
		s.ll.MoveToFront(e)
		return e.Value.(*cacheEntry).buf, true
	}
	return nil, false
}

func (c *cache) put(id PageID, buf []byte) {
	if c.cap == 0 {
		return
	}
	s := c.shard(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.m[id]; ok {
		e.Value.(*cacheEntry).buf = buf
		s.ll.MoveToFront(e)
		return
	}
	s.m[id] = s.ll.PushFront(&cacheEntry{id: id, buf: buf})
	for s.ll.Len() > s.cap {
		last := s.ll.Back()
		s.ll.Remove(last)
		delete(s.m, last.Value.(*cacheEntry).id)
	}
}

func (c *cache) clear() {
	for i := range c.shards {
		s := &c.shards[i]
		s.mu.Lock()
		s.ll.Init()
		clear(s.m)
		s.mu.Unlock()
	}
}

func (c *cache) len() int {
	n := 0
	for i := range c.shards {
		s := &c.shards[i]
		s.mu.Lock()
		n += s.ll.Len()
		s.mu.Unlock()
	}
	return n
}
