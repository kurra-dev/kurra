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
	// marks fingerprints the governance marks applied; empty for the
	// unmarked document.
	marks string
}

// docCache is a size-bounded least-recently-used cache of rendered
// packuments. The zero value is ready to use.
type docCache struct {
	mu    sync.Mutex
	items map[docKey]*list.Element
	order list.List // front is most recent
	bytes int
}

// renderedDoc is a rendered packument and the versions it lists, which the
// governance marks are asked about without parsing the body again.
type renderedDoc struct {
	body     []byte
	versions []string
}

func (d renderedDoc) size() int {
	n := len(d.body)
	for _, v := range d.versions {
		n += len(v)
	}
	return n
}

type docEntry struct {
	key docKey
	doc renderedDoc
}

func (c *docCache) get(k docKey) (renderedDoc, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[k]
	if !ok {
		return renderedDoc{}, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*docEntry).doc, true
}

func (c *docCache) put(k docKey, doc renderedDoc) {
	if doc.size() > docCacheMaxDoc {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = make(map[docKey]*list.Element)
	}
	if el, ok := c.items[k]; ok {
		c.bytes -= el.Value.(*docEntry).doc.size()
		el.Value.(*docEntry).doc = doc
		c.bytes += doc.size()
		c.order.MoveToFront(el)
	} else {
		c.items[k] = c.order.PushFront(&docEntry{key: k, doc: doc})
		c.bytes += doc.size()
	}
	for c.bytes > docCacheMaxBytes {
		last := c.order.Back()
		if last == nil {
			break
		}
		e := last.Value.(*docEntry)
		c.order.Remove(last)
		delete(c.items, e.key)
		c.bytes -= e.doc.size()
	}
}
