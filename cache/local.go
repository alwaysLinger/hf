package cache

import (
	"bytes"
	"container/list"
	"errors"
	"strings"
	"sync"
	"time"
)

// Local is a concurrency-safe, process-local byte cache. Create it with NewLocal.
// Expired entries are reclaimed on access or replacement, without a background task.
type Local struct {
	mu       sync.Mutex
	capacity int
	ttl      time.Duration
	entries  map[string]*localEntry
	used     list.List // least recently used first
	written  list.List // earliest expiry first because the TTL is fixed
}

type localEntry struct {
	key           string
	value         []byte
	writtenAt     time.Time
	used, written *list.Element
}

// NewLocal limits the cache to capacity entries. Both capacity and ttl must be positive.
func NewLocal(capacity int, ttl time.Duration) (*Local, error) {
	if capacity <= 0 || ttl <= 0 {
		return nil, errors.New("cache: local capacity and TTL must be positive")
	}
	return &Local{capacity: capacity, ttl: ttl, entries: make(map[string]*localEntry)}, nil
}

// Get returns a copy and reports a hit even for nil or empty values.
// A hit updates recency without extending the TTL.
func (c *Local) Get(key string) ([]byte, bool) {
	c.mu.Lock()
	e := c.entries[key]
	if e == nil {
		c.mu.Unlock()
		return nil, false
	}
	if time.Since(e.writtenAt) >= c.ttl {
		c.remove(e)
		c.mu.Unlock()
		return nil, false
	}
	c.used.MoveToBack(e.used)
	value := e.value // Set replaces the slice and never mutates its bytes.
	c.mu.Unlock()
	return bytes.Clone(value), true
}

// Set stores a copy of value under any string key and resets its TTL and recency.
// A full cache evicts an expired entry first, otherwise the least recently used.
func (c *Local) Set(key string, value []byte) {
	value = bytes.Clone(value)
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if e := c.entries[key]; e != nil {
		e.value, e.writtenAt = value, now
		c.used.MoveToBack(e.used)
		c.written.MoveToBack(e.written)
		return
	}
	if len(c.entries) == c.capacity {
		victim := c.written.Front().Value.(*localEntry)
		if now.Sub(victim.writtenAt) < c.ttl {
			victim = c.used.Front().Value.(*localEntry)
		}
		c.remove(victim)
	}
	e := &localEntry{key: strings.Clone(key), value: value, writtenAt: now}
	e.used = c.used.PushBack(e)
	e.written = c.written.PushBack(e)
	c.entries[e.key] = e
}

// Delete removes key if present.
func (c *Local) Delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[key]; e != nil {
		c.remove(e)
	}
}

func (c *Local) remove(e *localEntry) {
	delete(c.entries, e.key)
	c.used.Remove(e.used)
	c.written.Remove(e.written)
}
