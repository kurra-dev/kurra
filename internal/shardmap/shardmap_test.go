package shardmap

import (
	"fmt"
	"sync"
	"testing"
)

func TestBasicOperations(t *testing.T) {
	m := New[int](8)
	if _, ok := m.Load("a"); ok {
		t.Fatal("empty map has a")
	}
	m.Store("a", 1)
	if v, ok := m.Load("a"); !ok || v != 1 {
		t.Fatalf("Load = %d, %v", v, ok)
	}
	if actual, loaded := m.LoadOrStore("a", 9); !loaded || actual != 1 {
		t.Fatalf("LoadOrStore existing = %d, %v", actual, loaded)
	}
	if actual, loaded := m.LoadOrStore("b", 2); loaded || actual != 2 {
		t.Fatalf("LoadOrStore new = %d, %v", actual, loaded)
	}
	if m.Len() != 2 {
		t.Fatalf("Len = %d", m.Len())
	}
	m.Delete("a")
	if _, ok := m.Load("a"); ok || m.Len() != 1 {
		t.Fatal("Delete did not remove a")
	}
	m.Delete("missing") // not an error
}

// Update is a read-modify-write under the key's lock, so concurrent increments
// of one key all land.
func TestUpdateIsAtomic(t *testing.T) {
	m := New[int](4)
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 500 {
				m.Update("counter", func(old int, _ bool) (int, bool) { return old + 1, true })
			}
		}()
	}
	wg.Wait()
	if v, _ := m.Load("counter"); v != 64*500 {
		t.Fatalf("counter = %d, want %d", v, 64*500)
	}
}

func TestUpdateCanDelete(t *testing.T) {
	m := New[int](4)
	m.Store("k", 1)
	m.Update("k", func(int, bool) (int, bool) { return 0, false })
	if _, ok := m.Load("k"); ok {
		t.Fatal("Update with keep=false left the key")
	}
	// Deleting a key that was never there is a no-op.
	m.Update("never", func(int, bool) (int, bool) { return 0, false })
	if m.Len() != 0 {
		t.Fatalf("Len = %d", m.Len())
	}
}

func TestDeleteFuncAndDrain(t *testing.T) {
	m := New[int](8)
	for i := range 1000 {
		m.Store(fmt.Sprint("k", i), i)
	}
	if n := m.DeleteFunc(func(_ string, v int) bool { return v%2 == 0 }); n != 500 {
		t.Fatalf("DeleteFunc removed %d, want 500", n)
	}
	sum, count := 0, 0
	m.Range(func(_ string, v int) { sum += v; count++ })
	if count != 500 || sum != 250000 || m.Len() != 500 {
		t.Fatalf("Range saw %d entries summing %d, and left %d", count, sum, m.Len())
	}
	sum, count = 0, 0
	m.Drain(func(_ string, v int) { sum += v; count++ })
	if count != 500 || sum != 250000 {
		t.Fatalf("Drain saw %d entries summing %d", count, sum)
	}
	if m.Len() != 0 {
		t.Fatalf("Len = %d after Drain", m.Len())
	}
}

// A bounded store keeps each shard within its limit by evicting, and says so.
func TestStoreBoundedStaysWithinTheLimit(t *testing.T) {
	m := New[int](4)
	const perShard = 10
	evicted := 0
	for i := range 1000 {
		if m.StoreBounded(fmt.Sprint("k", i), i, perShard) {
			evicted++
		}
	}
	if m.Len() > 4*perShard {
		t.Fatalf("Len = %d, over the bound %d", m.Len(), 4*perShard)
	}
	if evicted != 1000-m.Len() {
		t.Fatalf("evicted %d, want %d", evicted, 1000-m.Len())
	}
	// Replacing an existing key never evicts.
	m2 := New[int](1)
	m2.StoreBounded("a", 1, 1)
	if m2.StoreBounded("a", 2, 1) {
		t.Fatal("replacing a key evicted something")
	}
}

// UpdateBounded keeps a shard within its limit, but only a new key costs an
// eviction, and an update that declines to keep the key stores nothing.
func TestUpdateBounded(t *testing.T) {
	m := New[int](1)
	set := func(v int) func(int, bool) (int, bool) { return func(int, bool) (int, bool) { return v, true } }
	m.UpdateBounded("a", 2, set(1))
	m.UpdateBounded("b", 2, set(2))
	if m.UpdateBounded("a", 2, set(10)) {
		t.Fatal("updating an existing key evicted")
	}
	if !m.UpdateBounded("c", 2, set(3)) {
		t.Fatal("a new key in a full shard did not evict")
	}
	if m.Len() != 2 {
		t.Fatalf("Len = %d, want 2", m.Len())
	}
	if m.UpdateBounded("d", 2, func(int, bool) (int, bool) { return 0, false }) {
		t.Fatal("declining to keep a key evicted something")
	}
	if m.Len() != 2 {
		t.Fatalf("Len = %d after a declined update", m.Len())
	}
}

// Keys spread over the shards, so no shard carries the load.
func TestKeysSpreadAcrossShards(t *testing.T) {
	m := New[struct{}](64)
	const n = 64_000
	for i := range n {
		m.Store(fmt.Sprintf("tenant:%d:npm/pkg-%d", i%50, i), struct{}{})
	}
	most := 0
	for _, s := range m.shards {
		s.mu.Lock()
		most = max(most, len(s.m))
		s.mu.Unlock()
	}
	if mean := n / 64; most > 2*mean {
		t.Fatalf("busiest shard holds %d entries, mean %d", most, mean)
	}
}

func TestShardCountIsRoundedUpToAPowerOfTwo(t *testing.T) {
	for in, want := range map[int]int{0: 1, 1: 1, 3: 4, 64: 64, 65: 128} {
		if got := len(New[int](in).shards); got != want {
			t.Errorf("New(%d) has %d shards, want %d", in, got, want)
		}
	}
}

func TestConcurrentMixedUse(t *testing.T) {
	m := New[int](16)
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 2000 {
				k := fmt.Sprint("k", (g*7+i)%300)
				switch i % 5 {
				case 0:
					m.Store(k, i)
				case 1:
					m.Load(k)
				case 2:
					m.Update(k, func(o int, _ bool) (int, bool) { return o + 1, true })
				case 3:
					m.LoadOrStore(k, 1)
				default:
					m.Delete(k)
				}
			}
		}()
	}
	wg.Wait()
	m.DeleteFunc(func(string, int) bool { return true })
	if m.Len() != 0 {
		t.Fatalf("Len = %d", m.Len())
	}
}
