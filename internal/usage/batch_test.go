package usage

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeBatchStore keeps what it is sent, summed per tenant and ecosystem, and
// can be told to fail or to hold a write until released.
type fakeBatchStore struct {
	mu      sync.Mutex
	stored  map[[2]string]Counters
	batches [][]Count
	// fail, while positive, fails that many more writes.
	fail int
	// hold, when set, is waited on inside each write; entered is signalled first.
	hold    chan struct{}
	entered chan struct{}
}

var errDown = errors.New("database down")

func (f *fakeBatchStore) RecordBatch(ctx context.Context, batch []Count) error {
	if f.hold != nil {
		f.entered <- struct{}{}
		select {
		case <-f.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail > 0 {
		f.fail--
		return errDown
	}
	if f.stored == nil {
		f.stored = map[[2]string]Counters{}
	}
	f.batches = append(f.batches, append([]Count(nil), batch...))
	for _, c := range batch {
		k := [2]string{c.TenantID, c.Ecosystem}
		s := f.stored[k]
		s.Ecosystem = c.Ecosystem
		s.RequestCount += c.Requests
		s.CacheHitCount += c.CacheHits
		s.BytesServed += c.BytesServed
		s.BytesRedirected += c.BytesRedirected
		f.stored[k] = s
	}
	return nil
}

func (f *fakeBatchStore) TenantUsage(_ context.Context, tenantID string) ([]Counters, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Counters
	for k, c := range f.stored {
		if k[0] == tenantID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeBatchStore) get(tenantID, ecosystem string) Counters {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stored[[2]string{tenantID, ecosystem}]
}

func (f *fakeBatchStore) setFail(n int) {
	f.mu.Lock()
	f.fail = n
	f.mu.Unlock()
}

// Records from many goroutines, with flushes (some failing) running all the
// while, sum exactly: nothing is lost and nothing is counted twice.
func TestBatcher_ConcurrentRecordsAndFlushesSumExactly(t *testing.T) {
	store := &fakeBatchStore{}
	b := NewBatcher(store, time.Hour)
	ctx := context.Background()

	const goroutines, each = 32, 500
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() {
			for i := range each {
				if i%2 == 0 {
					_ = b.RecordRequest(ctx, "t1", "npm", 3, true)
				} else {
					_ = b.RecordRedirect(ctx, "t1", "npm", 5, false)
				}
				if g%4 == 0 {
					_ = b.RecordRequest(ctx, "t2", "pypi", 1, false)
				}
			}
		})
	}
	stop := make(chan struct{})
	var flushes sync.WaitGroup
	flushes.Go(func() {
		for n := 0; ; n++ {
			select {
			case <-stop:
				return
			default:
			}
			if n%3 == 0 {
				store.setFail(1)
			}
			_ = b.Flush(ctx)
		}
	})
	wg.Wait()
	close(stop)
	flushes.Wait()
	store.setFail(0)
	if err := b.Flush(ctx); err != nil {
		t.Fatal(err)
	}

	half := int64(goroutines * each / 2)
	want := Counters{Ecosystem: "npm", RequestCount: 2 * half, CacheHitCount: half, BytesServed: 3 * half, BytesRedirected: 5 * half}
	if got := store.get("t1", "npm"); got != want {
		t.Fatalf("t1 = %+v, want %+v", got, want)
	}
	if got := store.get("t2", "pypi"); got.RequestCount != goroutines/4*each || got.BytesServed != goroutines/4*each {
		t.Fatalf("t2 = %+v, want %d requests", got, goroutines/4*each)
	}
	if n := b.pendingSize.Load(); n != 0 {
		t.Fatalf("pendingSize = %d after the last flush", n)
	}
}

// A record that arrives while a flush is writing is not in that flush and is
// in the next one.
func TestBatcher_RecordsDuringAFlushGoToTheNext(t *testing.T) {
	store := &fakeBatchStore{hold: make(chan struct{}), entered: make(chan struct{}, 1)}
	b := NewBatcher(store, time.Hour)
	ctx := context.Background()
	_ = b.RecordRequest(ctx, "t1", "npm", 10, false)

	done := make(chan error, 1)
	go func() { done <- b.Flush(ctx) }()
	<-store.entered
	_ = b.RecordRequest(ctx, "t1", "npm", 20, false)
	store.hold <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := store.get("t1", "npm"); got.RequestCount != 1 || got.BytesServed != 10 {
		t.Fatalf("after the first flush: %+v", got)
	}

	go func() { store.hold <- struct{}{} }()
	go func() { <-store.entered }()
	if err := b.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got := store.get("t1", "npm"); got.RequestCount != 2 || got.BytesServed != 30 {
		t.Fatalf("after the second flush: %+v", got)
	}
}

// A failed flush keeps its counts, merged with what came since, for the next.
func TestBatcher_FailedFlushIsRetried(t *testing.T) {
	store := &fakeBatchStore{fail: 1}
	b := NewBatcher(store, time.Hour)
	ctx := context.Background()
	_ = b.RecordRequest(ctx, "t1", "npm", 10, true)
	if err := b.Flush(ctx); !errors.Is(err, errDown) {
		t.Fatalf("Flush = %v, want the store's error", err)
	}
	_ = b.RecordRequest(ctx, "t1", "npm", 5, false)
	if err := b.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := store.get("t1", "npm"), (Counters{Ecosystem: "npm", RequestCount: 2, CacheHitCount: 1, BytesServed: 15}); got != want {
		t.Fatalf("stored %+v, want %+v", got, want)
	}
	if len(store.batches) != 1 || len(store.batches[0]) != 1 {
		t.Fatalf("batches = %+v, want one count in one write", store.batches)
	}
}

// The background loop retries a failing store until it takes the counts.
func TestBatcher_BackgroundFlushRetriesUntilStored(t *testing.T) {
	store := &fakeBatchStore{fail: 2}
	b := NewBatcher(store, 5*time.Millisecond)
	b.Start()
	t.Cleanup(func() { b.Close(context.Background()) })
	_ = b.RecordRequest(context.Background(), "t1", "npm", 7, false)

	deadline := time.Now().Add(5 * time.Second)
	for store.get("t1", "npm").RequestCount != 1 {
		if time.Now().After(deadline) {
			t.Fatal("the count never reached the store")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFlushBackoff_DoublesUpToTheCap(t *testing.T) {
	for _, tc := range []struct {
		interval time.Duration
		failures int
		want     time.Duration
	}{
		{5 * time.Second, 1, 10 * time.Second},
		{5 * time.Second, 3, 40 * time.Second},
		{5 * time.Second, 4, maxFlushBackoff},
		{5 * time.Second, 60, maxFlushBackoff},
		{2 * time.Minute, 1, 2 * time.Minute},
	} {
		if got := flushBackoff(tc.interval, tc.failures); got != tc.want {
			t.Errorf("flushBackoff(%v, %d) = %v, want %v", tc.interval, tc.failures, got, tc.want)
		}
	}
}

// Records on either side of midnight UTC stay apart, so the store can file
// each under its own day.
func TestBatcher_KeepsPeriodsApartAcrossMidnight(t *testing.T) {
	store := &fakeBatchStore{}
	b := NewBatcher(store, time.Hour)
	ctx := context.Background()
	midnight := time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)
	for _, at := range []time.Time{midnight.Add(-time.Second), midnight.Add(-14 * time.Minute), midnight.Add(time.Second)} {
		b.now = func() time.Time { return at }
		_ = b.RecordRequest(ctx, "t1", "npm", 1, false)
	}
	if err := b.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	periods := map[time.Time]int64{}
	for _, c := range store.batches[0] {
		periods[c.At] += c.Requests
	}
	want := map[time.Time]int64{midnight.Add(-Period): 2, midnight: 1}
	if len(periods) != len(want) || periods[midnight.Add(-Period)] != 2 || periods[midnight] != 1 {
		t.Fatalf("periods = %v, want %v", periods, want)
	}
}

// Recording never looks at its context: a client that has gone still counts.
func TestBatcher_RecordsOnACancelledContext(t *testing.T) {
	store := &fakeBatchStore{}
	b := NewBatcher(store, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.RecordRequest(ctx, "t1", "npm", 9, true); err != nil {
		t.Fatal(err)
	}
	if err := b.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := store.get("t1", "npm"); got.RequestCount != 1 || got.BytesServed != 9 {
		t.Fatalf("stored %+v", got)
	}
}

// Close writes what is pending, also when the loop never ran.
func TestBatcher_CloseFlushes(t *testing.T) {
	for _, start := range []bool{false, true} {
		store := &fakeBatchStore{}
		b := NewBatcher(store, time.Hour)
		if start {
			b.Start()
		}
		_ = b.RecordRedirect(context.Background(), "t1", "go", 100, true)
		b.Close(context.Background())
		if got := store.get("t1", "go"); got.RequestCount != 1 || got.BytesRedirected != 100 {
			t.Fatalf("started=%v: stored %+v after Close", start, got)
		}
		// A second Close is a no-op.
		b.Close(context.Background())
	}
}

func TestBatcher_CloseHonoursItsContext(t *testing.T) {
	store := &fakeBatchStore{hold: make(chan struct{}), entered: make(chan struct{}, 1)}
	b := NewBatcher(store, time.Hour)
	_ = b.RecordRequest(context.Background(), "t1", "npm", 1, false)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	b.Close(ctx)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Close took %v with a 50ms context", took)
	}
}

// TenantUsage reads back what is stored and what is pending, and nothing
// twice, also while a flush is writing.
func TestBatcher_TenantUsageAddsPending(t *testing.T) {
	store := &fakeBatchStore{}
	b := NewBatcher(store, time.Hour)
	ctx := context.Background()
	_ = b.RecordRequest(ctx, "t1", "pypi", 10, true)
	if err := b.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = b.RecordRequest(ctx, "t1", "pypi", 5, false)
	_ = b.RecordRedirect(ctx, "t1", "go", 7, false)
	_ = b.RecordRequest(ctx, "t2", "npm", 1, false)

	got, err := b.TenantUsage(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	want := []Counters{
		{Ecosystem: "go", RequestCount: 1, BytesRedirected: 7},
		{Ecosystem: "pypi", RequestCount: 2, CacheHitCount: 1, BytesServed: 15},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("TenantUsage = %+v, want %+v", got, want)
	}

	// Reads racing flushes always see every record exactly once.
	var reads atomic.Int64
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				_ = b.Flush(ctx)
			}
		}
	})
	for range 4 {
		wg.Go(func() {
			for range 200 {
				got, err := b.TenantUsage(ctx, "t1")
				if err != nil {
					t.Error(err)
					return
				}
				var n int64
				for _, c := range got {
					n += c.RequestCount
				}
				if n != 3 {
					t.Errorf("read %d requests, want 3: %+v", n, got)
					return
				}
				reads.Add(1)
			}
		})
	}
	for reads.Load() < 800 && !t.Failed() {
		time.Sleep(time.Millisecond)
	}
	close(stop)
	wg.Wait()
}

// Past maxPendingCounts a record that would add a count is dropped and
// counted; records for counts already pending still add up.
func TestBatcher_BoundsPendingCounts(t *testing.T) {
	store := &fakeBatchStore{}
	b := NewBatcher(store, time.Hour)
	ctx := context.Background()
	_ = b.RecordRequest(ctx, "t1", "npm", 1, false)
	b.pendingSize.Store(maxPendingCounts)
	_ = b.RecordRequest(ctx, "t1", "npm", 1, false)
	_ = b.RecordRequest(ctx, "t2", "npm", 1, false)
	if n := b.dropped.Load(); n != 1 {
		t.Fatalf("dropped = %d, want 1", n)
	}
	b.pendingSize.Store(1)
	if err := b.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got := store.get("t1", "npm"); got.RequestCount != 2 {
		t.Fatalf("t1 = %+v, want 2 requests", got)
	}
	if got := store.get("t2", "npm"); got.RequestCount != 0 {
		t.Fatalf("t2 = %+v, want its record dropped", got)
	}
	if n := b.dropped.Load(); n != 0 {
		t.Fatalf("dropped = %d after the flush reported it", n)
	}
}
