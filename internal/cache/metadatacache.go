package cache

import (
	"container/list"
	"sync"
	"time"
)

// defaultMetadataCacheSize bounds how many distinct live-proxied metadata
// documents Gateway.metaCache remembers an ETag+body for — see
// WithMetadataCacheSize. Purely a memory bound: a full cache doesn't
// break anything, it just means the least-recently-used entry stops being
// eligible for a conditional-request saving until it's requested again.
const defaultMetadataCacheSize = 4096

// cachedMetadata is one metadataCache entry: the last body Gateway saw for
// a key, plus the ETag it came with, so the next fetch can send
// If-None-Match and skip paying for the body again if it's unchanged.
type cachedMetadata struct {
	etag        string
	body        []byte
	contentType string
	// link is the Link header of a paginated listing.
	link string
	// fetchedAt is when upstream last confirmed this body (a 200 or a
	// 304); stale-serve is bounded by its age.
	fetchedAt time.Time
}

// metadataCache is a small in-process, size-bounded LRU that
// Gateway.FetchMetadataLive uses to remember the last body+ETag seen per
// key, so a repeat request for an unchanged upstream document can be
// served from a 304 instead of a full re-fetch. Deliberately in-memory
// only, not backed by storage.Store: unlike a cached artifact (shared
// across replicas because staleness would be observable), this only ever
// backs a live proxy that revalidates with upstream on every single
// request — a miss here (a cold replica, or an evicted entry) costs one
// extra full fetch, never staleness, so there's no correctness reason to
// pay for cross-replica coordination. The same entry doubles as the
// stale-if-error copy during an upstream outage (see staleServable), where
// a miss just means no stale copy on that replica. See docs/npm/README.md.
type metadataCache struct {
	mu      sync.Mutex
	cap     int
	entries map[string]*list.Element
	order   *list.List // front = most recently used
}

type metadataCacheEntry struct {
	key   string
	value cachedMetadata
}

// newMetadataCache returns a metadataCache holding at most capacity
// entries. capacity <= 0 uses defaultMetadataCacheSize.
func newMetadataCache(capacity int) *metadataCache {
	if capacity <= 0 {
		capacity = defaultMetadataCacheSize
	}
	return &metadataCache{cap: capacity, entries: make(map[string]*list.Element), order: list.New()}
}

func (c *metadataCache) get(key string) (cachedMetadata, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.entries[key]
	if !ok {
		return cachedMetadata{}, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*metadataCacheEntry).value, true
}

func (c *metadataCache) delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.entries[key]; ok {
		c.order.Remove(el)
		delete(c.entries, key)
	}
}

func (c *metadataCache) set(key string, value cachedMetadata) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.entries[key]; ok {
		el.Value.(*metadataCacheEntry).value = value
		c.order.MoveToFront(el)
		return
	}

	el := c.order.PushFront(&metadataCacheEntry{key: key, value: value})
	c.entries[key] = el

	if c.order.Len() > c.cap {
		oldest := c.order.Back()
		if oldest != nil {
			c.order.Remove(oldest)
			delete(c.entries, oldest.Value.(*metadataCacheEntry).key)
		}
	}
}
