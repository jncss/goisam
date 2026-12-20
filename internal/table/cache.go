package table

import (
	"bytes"
	"sync"
)

// Cache keeps the definitions of the tables between transactions, already
// parsed. Parsing the JSON of one costs several times more than looking up a
// record. The zero value is ready to use, and several goroutines can use it at
// once.
//
// A definition is only used if the catalog holds exactly the bytes it came from.
// That is why nothing has to be invalidated: not when a schema changes, nor when
// a transaction is undone, nor when another process writes, and a long read
// still sees the definition of its moment.
type Cache struct {
	mu      sync.RWMutex
	entries map[string]cached // by table name: the last one used
}

type cached struct {
	raw []byte // as it is in the catalog
	s   *schema
}

// maxCached limits the definitions kept, so that a program that creates and
// drops tables all the time does not fill the memory.
const maxCached = 1000

// get returns the definition that raw describes, or nil. c can be nil.
func (c *Cache) get(name string, raw []byte) *schema {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	e := c.entries[name]
	c.mu.RUnlock()
	if e.s == nil || !bytes.Equal(e.raw, raw) {
		return nil
	}
	return e.s
}

// put keeps a definition. raw must not be modified afterwards.
func (c *Cache) put(raw []byte, s *schema) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[s.meta.Name]; !ok && len(c.entries) >= maxCached || c.entries == nil {
		c.entries = map[string]cached{}
	}
	c.entries[s.meta.Name] = cached{raw, s}
}
