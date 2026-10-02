package npmhosted

import (
	"container/list"
	"sync"
)

const (
	// docCacheMaxBytes bounds the rendered documents kept in memory;
	// docCacheMaxDoc keeps one very large packument from evicting the rest.
	docCacheMaxBytes = 32 << 20
	docCacheMaxDoc   = 4 << 20
)

// docKey identifies one rendered packument. It carries the package row's
// id, revision and update time, so a write to the package makes every
// earlier entry unreachable: there is nothing to invalidate. The base URL
// and the variant (full or abbreviated) change the bytes too.
type docKey struct {
	registryID  string
	name        string
	packageID   string
	rev         int64
	updatedNano int64
	base        string
	abbreviated bool
}

// docCache is a size-bounded least-recently-used cache of rendered
// packuments. The zero value is ready to use.
type docCache struct {
	mu    sync.Mutex
	items map[docKey]*list.Element
	order list.List // front is most recent
	bytes int
}

type docEntry struct {
	key  docKey
	body []byte
}

func (c *docCache) get(k docKey) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[k]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*docEntry).body, true
}

func (c *docCache) put(k docKey, body []byte) {
	if len(body) > docCacheMaxDoc {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = make(map[docKey]*list.Element)
	}
	if el, ok := c.items[k]; ok {
		c.bytes -= len(el.Value.(*docEntry).body)
		el.Value.(*docEntry).body = body
		c.bytes += len(body)
		c.order.MoveToFront(el)
	} else {
		c.items[k] = c.order.PushFront(&docEntry{key: k, body: body})
		c.bytes += len(body)
	}
	for c.bytes > docCacheMaxBytes {
		last := c.order.Back()
		if last == nil {
			break
		}
		e := last.Value.(*docEntry)
		c.order.Remove(last)
		delete(c.items, e.key)
		c.bytes -= len(e.body)
	}
}
