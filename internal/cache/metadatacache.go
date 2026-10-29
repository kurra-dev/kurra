package cache

import (
	"container/list"
	"strings"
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
	// registryID is the mirror registry the document was fetched through, so
	// a change to that registry's upstream can drop it (dropRegistry).
	registryID string
	// fetchedAt is when upstream last confirmed this body (a 200 or a
	// 304); freshness and stale-serve are bounded by its age.
	fetchedAt time.Time
	// fresh is how long after fetchedAt the body is served without asking
	// the upstream, and swr how much longer it may still be served while
	// one background request revalidates it. See metadataLifetime.
	fresh, swr time.Duration
}

// metadataCache is a small in-process, size-bounded LRU that
// Gateway.FetchMetadataLive uses to remember the last body+ETag seen per
// key: a request within the copy's freshness lifetime is answered from it,
// and a later one revalidates with a conditional request, so an unchanged
// document costs a 304 instead of a full re-fetch. Deliberately in-memory
// only, not backed by storage.Store: the lifetime is short (a minute by
// default), so a miss here (a cold replica, or an evicted entry) costs one
// extra full fetch and replicas disagree for at most that long, which is no
// reason to pay for cross-replica coordination. The same entry doubles as
// the stale-if-error copy during an upstream outage (see serveStale), where
// a miss just means no stale copy on that replica. See docs/npm/README.md.
type metadataCache struct {
	mu       sync.Mutex
	cap      int
	maxBytes int64
	bytes    int64
	entries  map[string]*list.Element
	order    *list.List // front = most recently used
	// floors holds, per registry id, the registries.Resolver epoch a request
	// must have resolved its registry at for its fetch to be kept (see
	// dropRegistry); floorAll applies to every registry. A request resolved
	// before a registry's upstream changed may be asking the old upstream.
	floors   map[string]uint64
	floorAll uint64
}

type metadataCacheEntry struct {
	key   string
	value cachedMetadata
}

// defaultMetadataCacheBytes bounds the bodies the cache holds in total, so a
// few very large documents (an apt Packages index is tens of megabytes) cannot
// fill the process's memory however few entries there are.
const defaultMetadataCacheBytes int64 = 512 << 20

// newMetadataCache returns a metadataCache holding at most capacity
// entries. capacity <= 0 uses defaultMetadataCacheSize.
func newMetadataCache(capacity int) *metadataCache {
	if capacity <= 0 {
		capacity = defaultMetadataCacheSize
	}
	return &metadataCache{cap: capacity, maxBytes: defaultMetadataCacheBytes, entries: make(map[string]*list.Element), order: list.New(), floors: map[string]uint64{}}
}

// remove drops el; the caller holds the lock.
func (c *metadataCache) remove(el *list.Element) {
	e := el.Value.(*metadataCacheEntry)
	c.order.Remove(el)
	delete(c.entries, e.key)
	c.bytes -= int64(len(e.value.body))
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

// withPrefix returns the entries whose key starts with prefix, most recently
// used first, without changing their order of use.
func (c *metadataCache) withPrefix(prefix string, limit int) map[string]cachedMetadata {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := map[string]cachedMetadata{}
	for el := c.order.Front(); el != nil && len(out) < limit; el = el.Next() {
		e := el.Value.(*metadataCacheEntry)
		if strings.HasPrefix(e.key, prefix) {
			out[e.key] = e.value
		}
	}
	return out
}

func (c *metadataCache) delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.entries[key]; ok {
		c.remove(el)
	}
}

// dropRegistry removes every entry of tenantID fetched through registryID, or
// every registry's entry when registryID is empty, and raises the registry's
// floor to floor, so a fetch by a request resolved at an earlier epoch is not
// kept. It walks the whole cache once; the request path never pays for it.
func (c *metadataCache) dropRegistry(tenantID, registryID string, floor uint64) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	if registryID == "" {
		c.floorAll = max(c.floorAll, floor)
	} else if floor > c.floors[registryID] {
		c.floors[registryID] = floor
	}
	tenantPrefix := tenantID + ":"
	dropped := 0
	for el := c.order.Front(); el != nil; {
		next := el.Next()
		e := el.Value.(*metadataCacheEntry)
		if e.value.registryID != "" && (registryID == "" || e.value.registryID == registryID && strings.HasPrefix(e.key, tenantPrefix)) {
			c.remove(el)
			dropped++
		}
		el = next
	}
	return dropped
}

// floor is the epoch registryID's requests must have been resolved at.
func (c *metadataCache) floor(registryID string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.floorLocked(registryID)
}

func (c *metadataCache) floorLocked(registryID string) uint64 {
	if registryID == "" {
		return 0
	}
	return max(c.floorAll, c.floors[registryID])
}

// setResolved is set for a fetch by a request whose registry was resolved at
// epoch (when known): it is not kept when the registry's floor is above that.
func (c *metadataCache) setResolved(epoch uint64, known bool, key string, value cachedMetadata) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if known && epoch < c.floorLocked(value.registryID) {
		return
	}
	c.setLocked(key, value)
}

// set remembers value under key, evicting the least recently used entries
// while the cache holds more than its entry or byte budget. A body larger
// than a quarter of the byte budget is not kept (any older copy under the key
// is dropped), so one document cannot push out everything else.
func (c *metadataCache) set(key string, value cachedMetadata) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setLocked(key, value)
}

func (c *metadataCache) setLocked(key string, value cachedMetadata) {
	if el, ok := c.entries[key]; ok {
		c.remove(el)
	}
	if int64(len(value.body)) > c.maxBytes/4 {
		return
	}

	c.entries[key] = c.order.PushFront(&metadataCacheEntry{key: key, value: value})
	c.bytes += int64(len(value.body))

	for c.order.Len() > c.cap || c.bytes > c.maxBytes {
		oldest := c.order.Back()
		if oldest == nil || oldest == c.entries[key] {
			break
		}
		c.remove(oldest)
	}
}
