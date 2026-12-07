package store

import "sync"

// A writer forgets what it changes before its write and after it (del one row, drop all of them).
type rowCache[T any] struct {
	mu  sync.Mutex
	gen uint64
	by  map[string]T
}

func (c *rowCache[T]) get(id string) (v T, token uint64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok = c.by[id]
	return v, c.gen, ok
}

func (c *rowCache[T]) put(id string, v T, token uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if token != c.gen {
		return
	}
	if c.by == nil {
		c.by = map[string]T{}
	}
	c.by[id] = v
}

func (c *rowCache[T]) del(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	delete(c.by, id)
}

func (c *rowCache[T]) drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	clear(c.by)
}
