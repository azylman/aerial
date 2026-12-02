package cache

import (
	"sync"
	"time"

	"example.com/dockyard/internal/store"
)

// DefaultTTL is the default in-memory cache lifetime for order lookups.
const DefaultTTL = 60 * time.Second

type entry struct {
	order     store.Order
	expiresAt time.Time
}

// StatusCache caches recent order records in memory to reduce read load on PostgreSQL.
type StatusCache struct {
	mu      sync.RWMutex
	ttl     time.Duration
	now     func() time.Time
	entries map[string]entry
}

// NewStatusCache creates a StatusCache with the given TTL.
func NewStatusCache(ttl time.Duration) *StatusCache {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &StatusCache{
		ttl:     ttl,
		now:     time.Now,
		entries: make(map[string]entry),
	}
}

// Get returns a cached order if present and unexpired.
func (c *StatusCache) Get(id string) (store.Order, bool) {
	c.mu.RLock()
	e, ok := c.entries[id]
	c.mu.RUnlock()
	if !ok {
		return store.Order{}, false
	}
	if c.now().After(e.expiresAt) {
		c.Invalidate(id)
		return store.Order{}, false
	}
	return e.order, true
}

// Set stores an order in the local replica cache.
func (c *StatusCache) Set(o store.Order) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[o.ID] = entry{
		order:     o,
		expiresAt: c.now().Add(c.ttl),
	}
}

// Invalidate removes an order from the local replica cache.
func (c *StatusCache) Invalidate(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, id)
}

// Len returns the number of currently stored entries.
func (c *StatusCache) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries)
}
