package postgres

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// fakeRows serves rows by (tenant, id) and counts loads. A row's Name
// carries its version, bumped by edit.
type fakeRows struct {
	mu      sync.Mutex
	version map[string]int
	missing map[string]bool
	fail    error
	loads   atomic.Int64
	// gate, when set, is called by every load after it read its row.
	gate func(ctx context.Context)
}

func newFakeRows() *fakeRows {
	return &fakeRows{version: map[string]int{}, missing: map[string]bool{}}
}

func (f *fakeRows) edit(tenantID, id string) {
	f.mu.Lock()
	f.version[resolveKey(tenantID, id)]++
	f.mu.Unlock()
}

func (f *fakeRows) load(ctx context.Context, tenantID, id string) (dbCredential, error) {
	f.loads.Add(1)
	f.mu.Lock()
	key := resolveKey(tenantID, id)
	v, missing, fail, gate := f.version[key], f.missing[key], f.fail, f.gate
	f.mu.Unlock()
	if fail != nil {
		return dbCredential{}, fail
	}
	if missing {
		return dbCredential{}, upstreamcred.ErrNotFound
	}
	row := dbCredential{ID: id, TenantID: tenantID, Name: "v" + strconv.Itoa(v), AllowedUpstreams: []string{"https://a.example"}}
	if gate != nil {
		gate(ctx)
	}
	return row, nil
}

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

func testCache() (*resolveCache, *fakeClock) {
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	c := newResolveCache()
	c.now = clock.now
	return &c, clock
}

func mustGet(t *testing.T, c *resolveCache, f *fakeRows, tenantID, id string) dbCredential {
	t.Helper()
	row, err := c.get(context.Background(), tenantID, id, f.load)
	if err != nil {
		t.Fatalf("get(%s, %s): %v", tenantID, id, err)
	}
	return row
}

func TestResolveCacheHitAfterMiss(t *testing.T) {
	c, _ := testCache()
	f := newFakeRows()
	mustGet(t, c, f, "t1", "c1")
	row := mustGet(t, c, f, "t1", "c1")
	if f.loads.Load() != 1 || row.ID != "c1" || row.TenantID != "t1" {
		t.Fatalf("loads = %d, row = %+v; want one load", f.loads.Load(), row)
	}
	// A caller's copy is its own.
	row.AllowedUpstreams[0] = "https://evil.example"
	if again := mustGet(t, c, f, "t1", "c1"); again.AllowedUpstreams[0] != "https://a.example" {
		t.Fatalf("cached row changed through a caller: %v", again.AllowedUpstreams)
	}
}

func TestResolveCacheTTLExpiry(t *testing.T) {
	c, clock := testCache()
	f := newFakeRows()
	mustGet(t, c, f, "t1", "c1")
	clock.advance(DefaultResolveTTL - time.Millisecond)
	mustGet(t, c, f, "t1", "c1")
	if n := f.loads.Load(); n != 1 {
		t.Fatalf("loads within the TTL = %d, want 1", n)
	}
	f.edit("t1", "c1")
	clock.advance(time.Millisecond)
	if row := mustGet(t, c, f, "t1", "c1"); row.Name != "v1" || f.loads.Load() != 2 {
		t.Fatalf("after the TTL: row %q, loads %d; want a reload of v1", row.Name, f.loads.Load())
	}
}

func TestResolveCacheInvalidateIsPerTenant(t *testing.T) {
	c, _ := testCache()
	f := newFakeRows()
	mustGet(t, c, f, "t1", "c1")
	mustGet(t, c, f, "t2", "c1")
	if n := f.loads.Load(); n != 2 {
		t.Fatalf("loads for one id in two tenants = %d, want 2", n)
	}
	f.edit("t1", "c1")
	c.invalidate("t1")
	if row := mustGet(t, c, f, "t1", "c1"); row.Name != "v1" || row.TenantID != "t1" {
		t.Fatalf("after invalidate: %+v, want t1's v1", row)
	}
	if row := mustGet(t, c, f, "t2", "c1"); row.TenantID != "t2" {
		t.Fatalf("t2 got %+v", row)
	}
	if n := f.loads.Load(); n != 3 {
		t.Fatalf("loads = %d, want 3: t2's entry outlives t1's invalidation", n)
	}
}

func TestResolveCacheErrorsNotCached(t *testing.T) {
	c, _ := testCache()
	f := newFakeRows()
	f.missing[resolveKey("t1", "gone")] = true
	for range 2 {
		if _, err := c.get(context.Background(), "t1", "gone", f.load); !errors.Is(err, upstreamcred.ErrNotFound) {
			t.Fatalf("get = %v, want ErrNotFound", err)
		}
	}
	boom := errors.New("boom")
	f.fail = boom
	for range 2 {
		if _, err := c.get(context.Background(), "t1", "c1", f.load); !errors.Is(err, boom) {
			t.Fatalf("get = %v, want boom", err)
		}
	}
	if n, l := f.loads.Load(), c.len(); n != 4 || l != 0 {
		t.Fatalf("loads = %d, entries = %d; want 4 loads and nothing cached", n, l)
	}
	f.fail = nil
	mustGet(t, c, f, "t1", "c1")
	if n := f.loads.Load(); n != 5 {
		t.Fatalf("loads = %d, want 5", n)
	}
}

func TestResolveCacheCoalescesColdCalls(t *testing.T) {
	c, _ := testCache()
	f := newFakeRows()
	const callers = 64
	var started sync.WaitGroup
	started.Add(callers)
	release := make(chan struct{})
	f.gate = func(context.Context) { <-release }

	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for range callers {
		wg.Go(func() {
			started.Done()
			row, err := c.get(context.Background(), "t1", "c1", f.load)
			if err == nil && row.ID != "c1" {
				err = errors.New("wrong row " + row.ID)
			}
			errs <- err
		})
	}
	started.Wait()
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := f.loads.Load(); n != 1 {
		t.Fatalf("%d concurrent cold calls ran %d loads, want 1", callers, n)
	}
}

func TestResolveCacheCancelledCallerDoesNotFailOthers(t *testing.T) {
	c, _ := testCache()
	f := newFakeRows()
	entered := make(chan struct{})
	release := make(chan struct{})
	loadErr := make(chan error, 1)
	f.gate = func(ctx context.Context) {
		close(entered)
		<-release
		loadErr <- ctx.Err()
	}

	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := c.get(ctx, "t1", "c1", f.load)
		first <- err
	}()
	<-entered
	second := make(chan error, 1)
	go func() {
		_, err := c.get(context.Background(), "t1", "c1", f.load)
		second <- err
	}()
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller got %v, want context.Canceled", err)
	}
	close(release)
	if err := <-loadErr; err != nil {
		t.Fatalf("the shared load saw %v after its starter was cancelled", err)
	}
	if err := <-second; err != nil {
		t.Fatalf("the other caller got %v", err)
	}
	if n, l := f.loads.Load(), c.len(); n != 1 || l != 1 {
		t.Fatalf("loads = %d, entries = %d; want one load, cached", n, l)
	}
}

// A load that read its row before an invalidation finishes after it: its
// row is not cached, and a call made after the invalidation does not wait
// for it or take its row.
func TestResolveCacheLoadOverlappingInvalidateIsNotCached(t *testing.T) {
	c, _ := testCache()
	f := newFakeRows()
	read := make(chan struct{})
	release := make(chan struct{})
	var gated atomic.Bool
	f.gate = func(context.Context) {
		if gated.CompareAndSwap(false, true) {
			close(read)
			<-release
		}
	}

	stale := make(chan dbCredential, 1)
	go func() {
		row, err := c.get(context.Background(), "t1", "c1", f.load)
		if err != nil {
			t.Errorf("stale get: %v", err)
		}
		stale <- row
	}()
	<-read
	f.edit("t1", "c1")
	c.invalidate("t1")

	if row := mustGet(t, c, f, "t1", "c1"); row.Name != "v1" {
		t.Fatalf("a call after the invalidation got %q, want v1", row.Name)
	}
	close(release)
	if row := <-stale; row.Name != "v0" {
		t.Fatalf("the overlapping load returned %q, want v0", row.Name)
	}
	if row := mustGet(t, c, f, "t1", "c1"); row.Name != "v1" {
		t.Fatalf("after the overlapping load finished: %q, want v1", row.Name)
	}
	if n := f.loads.Load(); n != 2 {
		t.Fatalf("loads = %d, want 2", n)
	}
}

func TestResolveCacheBoundedEvictsExpiredFirst(t *testing.T) {
	c, clock := testCache()
	c.max = 2
	f := newFakeRows()
	mustGet(t, c, f, "t1", "old")
	clock.advance(DefaultResolveTTL / 2)
	mustGet(t, c, f, "t1", "live")
	clock.advance(DefaultResolveTTL/2 + time.Millisecond)
	mustGet(t, c, f, "t1", "new")
	if l := c.len(); l != 2 {
		t.Fatalf("entries = %d, want 2", l)
	}
	mustGet(t, c, f, "t1", "live")
	mustGet(t, c, f, "t1", "new")
	if n := f.loads.Load(); n != 3 {
		t.Fatalf("loads = %d, want 3: the expired entry made room", n)
	}

	// Full of live entries: one is dropped, the size holds.
	mustGet(t, c, f, "t1", "fourth")
	if l := c.len(); l != 2 {
		t.Fatalf("entries = %d, want 2", l)
	}
}

func TestResolveCacheTTLZeroDisables(t *testing.T) {
	c, _ := testCache()
	c.ttl = 0
	f := newFakeRows()
	for range 3 {
		mustGet(t, c, f, "t1", "c1")
	}
	if n, l := f.loads.Load(), c.len(); n != 3 || l != 0 {
		t.Fatalf("loads = %d, entries = %d; want 3 and 0", n, l)
	}
}
