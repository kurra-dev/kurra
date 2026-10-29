// Package hosteddoc caches the registry-wide documents of hosted registries:
// the indexes that name every package a registry holds, which clients fetch
// whole and often. A document is rebuilt when what it shows changes, not on
// every read.
//
// A document is cached under its registry, a variant (which document, and
// whatever else its bytes depend on, such as a base URL) and a version read
// from the database on every request: a generation that every write to the
// registry moves forward in its own transaction (see the postgres
// subpackage), or a fingerprint of the rows the document is built from. A
// request reads the version first and builds from rows read after it, so a
// cached document is never older than the version it is cached under, on any
// replica.
package hosteddoc

import (
	"container/list"
	"context"
	"sync"

	"golang.org/x/sync/singleflight"
)

// Default limits of a Cache.
const (
	DefaultMaxBytes = 32 << 20
	DefaultMaxDoc   = 8 << 20
)

// Key names one document of a registry at one version of its contents.
type Key struct {
	RegistryID string
	Variant    string
	Version    string
}

type slot struct{ registryID, variant string }

// Cache keeps the newest version of each registry's documents it has built,
// least recently used first out once they pass MaxBytes. A document larger
// than MaxDoc is built for its request and not kept. The zero value is ready
// to use.
type Cache[V any] struct {
	// MaxBytes and MaxDoc bound the cache; zero takes the defaults.
	MaxBytes, MaxDoc int

	mu     sync.Mutex
	items  map[slot]*list.Element
	order  list.List // front is most recent
	bytes  int
	flight singleflight.Group
}

type entry[V any] struct {
	slot    slot
	version string
	val     V
	size    int
}

// Get returns the document k names, building it with build when the cache
// holds no document of that version. Concurrent requests for the same
// document share one build. build runs detached from the cancellation of the
// request that started it, since others may be waiting on it; it reports the
// size of what it built, which counts against the limits.
func (c *Cache[V]) Get(ctx context.Context, k Key, build func(ctx context.Context) (V, int, error)) (V, error) {
	if v, ok := c.lookup(k); ok {
		return v, nil
	}
	ch := c.flight.DoChan(k.RegistryID+"\x00"+k.Variant+"\x00"+k.Version, func() (any, error) {
		if v, ok := c.lookup(k); ok {
			return v, nil
		}
		v, size, err := build(context.WithoutCancel(ctx))
		if err != nil {
			return nil, err
		}
		c.put(k, v, size)
		return v, nil
	})
	select {
	case r := <-ch:
		if r.Err != nil {
			var zero V
			return zero, r.Err
		}
		return r.Val.(V), nil
	case <-ctx.Done():
		var zero V
		return zero, ctx.Err()
	}
}

func (c *Cache[V]) lookup(k Key) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[slot{k.RegistryID, k.Variant}]
	if !ok || el.Value.(*entry[V]).version != k.Version {
		var zero V
		return zero, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*entry[V]).val, true
}

// put keeps v as the slot's document, replacing any other version: a
// document built from an older version replacing a newer one only costs the
// next request a rebuild.
func (c *Cache[V]) put(k Key, v V, size int) {
	maxBytes, maxDoc := c.MaxBytes, c.MaxDoc
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if maxDoc <= 0 {
		maxDoc = DefaultMaxDoc
	}
	s := slot{k.RegistryID, k.Variant}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[s]; ok {
		c.remove(el)
	}
	if size > maxDoc {
		return
	}
	if c.items == nil {
		c.items = make(map[slot]*list.Element)
	}
	c.items[s] = c.order.PushFront(&entry[V]{slot: s, version: k.Version, val: v, size: size})
	c.bytes += size
	for c.bytes > maxBytes {
		c.remove(c.order.Back())
	}
}

func (c *Cache[V]) remove(el *list.Element) {
	e := el.Value.(*entry[V])
	c.order.Remove(el)
	delete(c.items, e.slot)
	c.bytes -= e.size
}

// Len reports how many documents the cache holds.
func (c *Cache[V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}

// Bytes reports the size of the documents the cache holds.
func (c *Cache[V]) Bytes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes
}
