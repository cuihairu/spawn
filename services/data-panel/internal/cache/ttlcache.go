// Package cache provides an in-process TTL+LRU key-value cache (the read cache for the community model layer).
//
// See "Database integration -> design decisions" in docs/development-guide.md for the rationale:
// there is currently no multi-instance deployment and CI has no Redis service, so an in-process
// cache is semantically correct with zero external dependencies; when cross-process invalidation
// is needed, replace it with go-zero cache.Cache (Redis) at the same hook point.
package cache

import (
	"container/list"
	"sync"
	"time"
)

// Cache is an in-process key-value cache: TTL expiry + LRU capacity cap.
// It must be constructed via New (the zero value is unusable). ttl<=0 disables it: Get never hits, Set is a no-op.
// The clock is injected via the now field so tests can replace it to avoid real sleeps.
type Cache[K comparable, V any] struct {
	ttl time.Duration
	max int
	now func() time.Time

	mu    sync.Mutex
	ll    *list.List // front = most recently used
	items map[K]*list.Element
}

type entry[K comparable, V any] struct {
	key       K
	val       V
	expiresAt time.Time
}

// New constructs the cache. ttl<=0 returns a disabled cache; max<=0 uses the default 1024.
func New[K comparable, V any](ttl time.Duration, max int) *Cache[K, V] {
	if max <= 0 {
		max = 1024
	}
	return &Cache[K, V]{
		ttl:   ttl,
		max:   max,
		now:   time.Now,
		ll:    list.New(),
		items: make(map[K]*list.Element),
	}
}

// Get fetches a value; on a hit it refreshes the entry's LRU position. Expired entries are removed in place.
func (c *Cache[K, V]) Get(key K) (V, bool) {
	var zero V
	if c.ttl <= 0 {
		return zero, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.items[key]
	if !ok {
		return zero, false
	}
	ent := el.Value.(*entry[K, V])
	if c.now().After(ent.expiresAt) {
		c.ll.Remove(el)
		delete(c.items, key)
		return zero, false
	}
	c.ll.MoveToFront(el)
	return ent.val, true
}

// Set writes (or refreshes) a key-value and resets its expiry; evicts the least recently used entry when over capacity.
func (c *Cache[K, V]) Set(key K, val V) {
	if c.ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	if el, ok := c.items[key]; ok {
		ent := el.Value.(*entry[K, V])
		ent.val = val
		ent.expiresAt = now.Add(c.ttl)
		c.ll.MoveToFront(el)
		return
	}
	c.items[key] = c.ll.PushFront(&entry[K, V]{key: key, val: val, expiresAt: now.Add(c.ttl)})
	for c.ll.Len() > c.max {
		back := c.ll.Back()
		c.ll.Remove(back)
		delete(c.items, back.Value.(*entry[K, V]).key)
	}
}

// Delete removes a key (the invalidation point on the model layer's write path).
func (c *Cache[K, V]) Delete(key K) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.ll.Remove(el)
		delete(c.items, key)
	}
}

// Len returns the current number of live entries (including expired items not yet cleaned up by Get).
func (c *Cache[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}
