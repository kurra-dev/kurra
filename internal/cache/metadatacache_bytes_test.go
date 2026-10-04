package cache

import (
	"bytes"
	"fmt"
	"testing"
)

func TestMetadataCache_ByteBudgetEvictsLeastRecentlyUsed(t *testing.T) {
	c := newMetadataCache(100)
	c.maxBytes = 400
	body := bytes.Repeat([]byte("x"), 100)
	for _, k := range []string{"a", "b", "c", "d"} {
		c.set(k, cachedMetadata{body: body})
	}
	c.get("a") // a is now the most recently used
	c.set("e", cachedMetadata{body: body})
	if _, ok := c.get("b"); ok {
		t.Fatal("b should have been evicted to stay within the byte budget")
	}
	for _, k := range []string{"a", "c", "d", "e"} {
		if _, ok := c.get(k); !ok {
			t.Fatalf("%s should still be cached", k)
		}
	}
	if c.bytes != 400 {
		t.Fatalf("bytes = %d, want 400", c.bytes)
	}
}

// One document larger than a quarter of the budget is not kept, and does not
// push the others out.
func TestMetadataCache_OversizedBodyIsNotKept(t *testing.T) {
	c := newMetadataCache(100)
	c.maxBytes = 400
	c.set("small", cachedMetadata{body: bytes.Repeat([]byte("x"), 50)})
	c.set("big", cachedMetadata{body: bytes.Repeat([]byte("x"), 101)})
	if _, ok := c.get("big"); ok {
		t.Fatal("an oversized body was kept")
	}
	if _, ok := c.get("small"); !ok {
		t.Fatal("an oversized body evicted another entry")
	}
	// A newer, oversized copy replaces nothing: the older one is dropped so a
	// stale body is never served for it.
	c.set("small", cachedMetadata{body: bytes.Repeat([]byte("y"), 200)})
	if _, ok := c.get("small"); ok {
		t.Fatal("the old body of a key was kept after a larger one replaced it")
	}
	if c.bytes != 0 {
		t.Fatalf("bytes = %d, want 0", c.bytes)
	}
}

func TestMetadataCache_ReplacingAnEntryAdjustsBytes(t *testing.T) {
	c := newMetadataCache(10)
	c.maxBytes = 1000
	c.set("a", cachedMetadata{body: make([]byte, 100)})
	c.set("a", cachedMetadata{body: make([]byte, 30)})
	c.delete("missing")
	if c.bytes != 30 || c.order.Len() != 1 {
		t.Fatalf("bytes = %d, entries = %d, want 30 and 1", c.bytes, c.order.Len())
	}
	c.delete("a")
	if c.bytes != 0 || c.order.Len() != 0 {
		t.Fatalf("bytes = %d, entries = %d after delete", c.bytes, c.order.Len())
	}
}

func TestMetadataCache_EntryLimitStillApplies(t *testing.T) {
	c := newMetadataCache(3)
	for i := 0; i < 10; i++ {
		c.set(fmt.Sprint(i), cachedMetadata{body: []byte("x")})
	}
	if c.order.Len() != 3 || c.bytes != 3 {
		t.Fatalf("entries = %d, bytes = %d, want 3 and 3", c.order.Len(), c.bytes)
	}
}
