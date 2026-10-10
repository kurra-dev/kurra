package cache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// memLeaser is a FetchLeaser shared by several gateways in one process, the way
// a Valkey instance is shared by several replicas.
type memLeaser struct {
	mu       sync.Mutex
	held     map[string]string
	acquires int
	err      error
}

func newMemLeaser() *memLeaser { return &memLeaser{held: map[string]string{}} }

func (l *memLeaser) Acquire(_ context.Context, key string, _ time.Duration) (FetchLease, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.acquires++
	if l.err != nil {
		return nil, false, l.err
	}
	if _, taken := l.held[key]; taken {
		return nil, false, nil
	}
	l.held[key] = key
	return &memLease{l: l, key: key}, true, nil
}

func (l *memLeaser) holds(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.held[key]
	return ok
}

// expire drops a lease as its TTL would.
func (l *memLeaser) expire(key string) {
	l.mu.Lock()
	delete(l.held, key)
	l.mu.Unlock()
}

type memLease struct {
	l   *memLeaser
	key string
}

func (m *memLease) Extend(context.Context, time.Duration) bool { return m.l.holds(m.key) }

func (m *memLease) Release(context.Context) { m.l.expire(m.key) }

func replica(t *testing.T, store storage.Store, adapter registry.Adapter, leaser FetchLeaser) *Gateway {
	t.Helper()
	gw := robustnessGateway(t, store, adapter)
	gw.Leaser = leaser
	gw.leasePoll = 5 * time.Millisecond
	return gw
}

// Replicas that all miss on one cold artifact make one upstream fetch between
// them, not one each.
func TestLease_ReplicasMakeOneUpstreamFetch(t *testing.T) {
	store := memstore.New()
	leaser := newMemLeaser()
	upstream := &blockingAdapter{name: "npm", body: "bytes", release: make(chan struct{})}
	a, b, c := replica(t, store, upstream, leaser), replica(t, store, upstream, leaser), replica(t, store, upstream, leaser)

	results := make(chan error, 3)
	for _, gw := range []*Gateway{a, b, c} {
		go func() { results <- fetchFor(gw, robustnessArtifact, upstream, FetchModeCacheFirst) }()
	}
	for upstream.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // the others are queued behind the lease
	close(upstream.release)
	for range 3 {
		if err := <-results; err != nil {
			t.Fatalf("fetch: %v", err)
		}
	}
	if n := upstream.calls.Load(); n != 1 {
		t.Fatalf("the upstream was fetched %d times, want 1", n)
	}
	if leaser.holds(storageKey(robustnessPrincipal, robustnessArtifact)) {
		t.Fatal("the lease was not released")
	}
}

// If the replica holding the lease dies, a waiting one takes over.
func TestLease_AWaiterTakesOverWhenTheHolderDies(t *testing.T) {
	store := memstore.New()
	leaser := newMemLeaser()
	key := storageKey(robustnessPrincipal, robustnessArtifact)
	leaser.held[key] = "dead replica"
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := replica(t, store, adapter, leaser)

	done := make(chan error, 1)
	go func() { done <- fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst) }()
	time.Sleep(30 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("returned while another replica held the lease: %v", err)
	default:
	}
	leaser.expire(key)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("fetch after takeover: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the waiter never took over")
	}
}

// A lease store that is down must not stop fetches.
func TestLease_FailsOpenWhenTheLeaseStoreErrors(t *testing.T) {
	leaser := newMemLeaser()
	leaser.err = errors.New("valkey down")
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := replica(t, memstore.New(), adapter, leaser)
	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if adapter.calls != 1 {
		t.Fatalf("upstream calls = %d, want 1", adapter.calls)
	}
}

// A waiter does not wait for ever on a holder that keeps its lease.
func TestLease_AWaiterGivesUpWaitingAfterTheBound(t *testing.T) {
	leaser := newMemLeaser()
	key := storageKey(robustnessPrincipal, robustnessArtifact)
	leaser.held[key] = "stuck replica"
	adapter := &fakeAdapter{name: "npm", body: "bytes"}
	gw := replica(t, memstore.New(), adapter, leaser)
	gw.leaseMaxWait = 50 * time.Millisecond

	if err := fetchFor(gw, robustnessArtifact, adapter, FetchModeCacheFirst); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if adapter.calls != 1 {
		t.Fatalf("upstream calls = %d, want 1 once the wait ran out", adapter.calls)
	}
}

// Holding the lease is renewed while a long fetch runs.
func TestLease_IsExtendedWhileFetching(t *testing.T) {
	store := memstore.New()
	leaser := newMemLeaser()
	upstream := &blockingAdapter{name: "npm", body: "bytes", release: make(chan struct{})}
	gw := replica(t, store, upstream, leaser)
	gw.leaseTTL = 30 * time.Millisecond

	var extends int
	var mu sync.Mutex
	gw.Leaser = countingExtender{FetchLeaser: leaser, extends: &extends, mu: &mu}

	done := make(chan error, 1)
	go func() { done <- fetchFor(gw, robustnessArtifact, upstream, FetchModeCacheFirst) }()
	for upstream.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	close(upstream.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if extends == 0 {
		t.Fatal("the lease was never extended during a fetch longer than its TTL")
	}
}

type countingExtender struct {
	FetchLeaser
	extends *int
	mu      *sync.Mutex
}

func (c countingExtender) Acquire(ctx context.Context, key string, ttl time.Duration) (FetchLease, bool, error) {
	lease, ok, err := c.FetchLeaser.Acquire(ctx, key, ttl)
	if !ok || err != nil {
		return lease, ok, err
	}
	return countingLease{FetchLease: lease, extends: c.extends, mu: c.mu}, true, nil
}

type countingLease struct {
	FetchLease
	extends *int
	mu      *sync.Mutex
}

func (c countingLease) Extend(ctx context.Context, ttl time.Duration) bool {
	c.mu.Lock()
	*c.extends++
	c.mu.Unlock()
	return c.FetchLease.Extend(ctx, ttl)
}
