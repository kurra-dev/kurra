package bucket

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

var errDBDown = errors.New("connection refused")

// scriptedBucketStore answers ResolveBucket with whatever it is set to, and
// can hold each lookup until released.
type scriptedBucketStore struct {
	Store
	mu      sync.Mutex
	row     ResolvedBucket
	err     error
	lookups atomic.Int64
	// gate, when set, is waited on by each lookup; entered is signalled first.
	gate    chan struct{}
	entered chan struct{}
}

func (s *scriptedBucketStore) set(row ResolvedBucket, err error) {
	s.mu.Lock()
	s.row, s.err = row, err
	s.mu.Unlock()
}

// ResolveBucket answers with what it was set to when the lookup began.
func (s *scriptedBucketStore) ResolveBucket(context.Context, string) (ResolvedBucket, error) {
	s.lookups.Add(1)
	s.mu.Lock()
	row, err := s.row, s.err
	s.mu.Unlock()
	if s.gate != nil {
		s.entered <- struct{}{}
		<-s.gate
	}
	return row, err
}

// fakeClock is a settable now.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTestResolver(t *testing.T, store Store) (*Resolver, *fakeClock) {
	t.Helper()
	restore := newStore
	newStore = func(context.Context, STSSource, time.Duration, ResolvedBucket) (storage.Store, error) {
		return &countingFakeStore{}, nil
	}
	t.Cleanup(func() { newStore = restore })
	clock := &fakeClock{t: time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)}
	r := NewResolver(store, NewClientCache(nil, time.Minute))
	r.now = clock.now
	return r, clock
}

func row(name string) ResolvedBucket {
	return ResolvedBucket{Bucket: Bucket{TenantID: "t1", Name: name}}
}

// A lookup that fails once the cached row has expired serves that row rather
// than "no bucket", and does not ask again until lookupRetry has passed.
func TestResolver_ServesTheLastGoodRowWhenALookupFails(t *testing.T) {
	store := &scriptedBucketStore{row: row("b")}
	r, clock := newTestResolver(t, store)
	ctx := context.Background()
	if _, ok, err := r.ResolveStore(ctx, "t1"); err != nil || !ok {
		t.Fatalf("first ResolveStore = ok %v, err %v", ok, err)
	}

	store.set(ResolvedBucket{}, errDBDown)
	clock.advance(resolverCacheTTL + time.Second)
	for range 3 {
		if s, ok, err := r.ResolveStore(ctx, "t1"); err != nil || !ok || s == nil {
			t.Fatalf("ResolveStore during the outage = %v, ok %v, err %v; want the last good store", s, ok, err)
		}
	}
	if n := store.lookups.Load(); n != 2 {
		t.Fatalf("lookups = %d, want 2: one to fill, one failed retry", n)
	}
	clock.advance(lookupRetry + time.Second)
	store.set(row("b"), nil)
	if _, ok, err := r.ResolveStore(ctx, "t1"); err != nil || !ok {
		t.Fatalf("after recovery: ok %v, err %v", ok, err)
	}
	if n := store.lookups.Load(); n != 3 {
		t.Fatalf("lookups = %d, want a retry once lookupRetry passed", n)
	}
}

// With no row to fall back on, a failed lookup is an error, never "no
// bucket", and it is not cached: the next request asks again.
func TestResolver_FailureWithoutARowIsAnErrorAndNotCached(t *testing.T) {
	store := &scriptedBucketStore{err: errDBDown}
	r, _ := newTestResolver(t, store)
	ctx := context.Background()
	_, ok, err := r.ResolveStore(ctx, "t1")
	if !errors.Is(err, errDBDown) || ok {
		t.Fatalf("ResolveStore = ok %v, err %v; want the lookup's error", ok, err)
	}
	store.set(row("b"), nil)
	if _, ok, err := r.ResolveStore(ctx, "t1"); err != nil || !ok {
		t.Fatalf("after recovery: ok %v, err %v; the failure must not have been cached", ok, err)
	}
}

// A tenant that has no bucket is cached as such for the TTL, as before.
func TestResolver_CachesNotFound(t *testing.T) {
	store := &scriptedBucketStore{err: ErrNotFound}
	r, clock := newTestResolver(t, store)
	ctx := context.Background()
	for range 2 {
		if s, ok, err := r.ResolveStore(ctx, "t1"); err != nil || ok || s != nil {
			t.Fatalf("ResolveStore = %v, ok %v, err %v; want not configured", s, ok, err)
		}
	}
	if n := store.lookups.Load(); n != 1 {
		t.Fatalf("lookups = %d, want 1", n)
	}
	clock.advance(resolverCacheTTL + time.Second)
	store.set(ResolvedBucket{}, errDBDown)
	if _, _, err := r.ResolveStore(ctx, "t1"); !errors.Is(err, errDBDown) {
		t.Fatalf("err = %v: an outage after a not-found must say so, not repeat not-found", err)
	}
}

// Requests that all miss at once share one lookup.
func TestResolver_ConcurrentMissesShareOneLookup(t *testing.T) {
	store := &scriptedBucketStore{row: row("b"), gate: make(chan struct{}), entered: make(chan struct{}, 1)}
	r, _ := newTestResolver(t, store)
	const callers = 32
	var wg sync.WaitGroup
	var waiting atomic.Int64
	errs := make(chan error, callers)
	for range callers {
		wg.Go(func() {
			waiting.Add(1)
			if _, ok, err := r.ResolveStore(context.Background(), "t1"); err != nil || !ok {
				errs <- errors.Join(err, errors.New("not found"))
			}
		})
	}
	<-store.entered
	for waiting.Load() < callers {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond)
	close(store.gate)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if n := store.lookups.Load(); n != 1 {
		t.Fatalf("lookups = %d for %d concurrent misses, want 1", n, callers)
	}
}

// An Invalidate that lands while a lookup runs keeps that lookup's result out
// of the cache, and a request after it does not join the old lookup.
func TestResolver_InvalidateDuringALookup(t *testing.T) {
	store := &scriptedBucketStore{row: row("old"), gate: make(chan struct{}), entered: make(chan struct{}, 2)}
	r, _ := newTestResolver(t, store)
	ctx := context.Background()

	first := make(chan ResolvedBucket, 1)
	go func() {
		b, _, _ := r.getBucket(ctx, "t1")
		first <- b
	}()
	<-store.entered
	store.set(row("new"), nil)
	r.Invalidate("t1")

	second := make(chan ResolvedBucket, 1)
	go func() {
		b, _, _ := r.getBucket(ctx, "t1")
		second <- b
	}()
	<-store.entered
	close(store.gate)

	if b := <-first; b.Name != "old" {
		t.Fatalf("the request from before the change got %q", b.Name)
	}
	if b := <-second; b.Name != "new" {
		t.Fatalf("the request after Invalidate got %q, want the new row", b.Name)
	}
	if b, _, _ := r.getBucket(ctx, "t1"); b.Name != "new" {
		t.Fatalf("cached row = %q, want the new one", b.Name)
	}
	if n := store.lookups.Load(); n != 2 {
		t.Fatalf("lookups = %d, want 2", n)
	}
}

// A caller that gives up stops waiting; the lookup it began still fills the
// cache for the next one.
func TestResolver_CallerCancelDoesNotAbandonTheLookup(t *testing.T) {
	store := &scriptedBucketStore{row: row("b"), gate: make(chan struct{}), entered: make(chan struct{}, 1)}
	r, _ := newTestResolver(t, store)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, err := r.ResolveStore(ctx, "t1")
		done <- err
	}()
	<-store.entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	close(store.gate)
	deadline := time.Now().Add(5 * time.Second)
	for {
		r.mu.Lock()
		_, cached := r.entries["t1"]
		r.mu.Unlock()
		if cached {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the lookup never filled the cache")
		}
		time.Sleep(time.Millisecond)
	}
	if _, ok, err := r.ResolveStore(context.Background(), "t1"); err != nil || !ok || store.lookups.Load() != 1 {
		t.Fatalf("ok %v, err %v, lookups %d; want the cached row", ok, err, store.lookups.Load())
	}
}
