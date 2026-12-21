package mm

import (
	"strings"
	"sync"
	"time"
)

type cacheEntry[V any] struct {
	value   V
	expires time.Time
}

// ttlCache is a tiny concurrency-safe cache with per-entry expiry.
type ttlCache[V any] struct {
	mu    sync.Mutex
	items map[string]cacheEntry[V]
}

func newTTLCache[V any]() *ttlCache[V] {
	return &ttlCache[V]{items: make(map[string]cacheEntry[V])}
}

func (c *ttlCache[V]) Get(key string, now time.Time) (V, bool) {
	var zero V
	if c == nil {
		return zero, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[key]
	if !ok || !now.Before(e.expires) {
		if ok {
			delete(c.items, key)
		}
		return zero, false
	}
	return e.value, true
}

func (c *ttlCache[V]) Set(key string, value V, ttl time.Duration, now time.Time) {
	if c == nil || ttl <= 0 {
		return
	}
	c.mu.Lock()
	c.items[key] = cacheEntry[V]{value: value, expires: now.Add(ttl)}
	c.mu.Unlock()
}

func (c *ttlCache[V]) Delete(key string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	delete(c.items, key)
	c.mu.Unlock()
}

func (c *ttlCache[V]) DeletePrefix(prefix string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	for k := range c.items {
		if strings.HasPrefix(k, prefix) {
			delete(c.items, k)
		}
	}
	c.mu.Unlock()
}

func (c *ttlCache[V]) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.items = make(map[string]cacheEntry[V])
	c.mu.Unlock()
}
