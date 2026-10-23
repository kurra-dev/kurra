package catalog

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/registry"
)

type fakeRecorder struct {
	mu       sync.Mutex
	accesses int
	caches   int
	batches  [][]AccessCount
	fail     error
	// failAfter, when positive, fails every batch once that many have been written.
	failAfter int
}

func (f *fakeRecorder) RecordCache(context.Context, string, string, registry.Artifact, int64, string, string, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.caches++
	return nil
}

func (f *fakeRecorder) RecordAccess(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accesses++
	return nil
}

func (f *fakeRecorder) RecordAccessBatch(_ context.Context, batch []AccessCount) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	if f.failAfter > 0 && len(f.batches) >= f.failAfter {
		return errors.New("database down")
	}
	f.batches = append(f.batches, batch)
	return nil
}

func (f *fakeRecorder) counts() map[string]int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int64{}
	for _, b := range f.batches {
		for _, a := range b {
			out[a.StorageKey] += a.Count
		}
	}
	return out
}

// Recording a hit does no I/O: the cost of a hit must not include a database
// round trip.
func TestAccessBatcher_RecordAccessDoesNoWork(t *testing.T) {
	f := &fakeRecorder{}
	b := NewAccessBatcher(f, time.Hour)
	for range 100 {
		if err := b.RecordAccess(context.Background(), "k"); err != nil {
			t.Fatal(err)
		}
	}
	if f.accesses != 0 || len(f.batches) != 0 {
		t.Fatalf("hits reached the database: %d single, %d batches", f.accesses, len(f.batches))
	}
}

func TestAccessBatcher_FlushWritesOneRowPerKeyWithItsCount(t *testing.T) {
	f := &fakeRecorder{}
	b := NewAccessBatcher(f, time.Hour)
	for _, k := range []string{"a", "a", "b", "a"} {
		_ = b.RecordAccess(context.Background(), k)
	}
	if err := b.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.counts(); got["a"] != 3 || got["b"] != 1 || len(f.batches) != 1 {
		t.Fatalf("counts = %v in %d batch(es), want a:3 b:1 in one", got, len(f.batches))
	}
	if err := b.Flush(context.Background()); err != nil || len(f.batches) != 1 {
		t.Fatalf("an empty flush wrote again: %v, %d batches", err, len(f.batches))
	}
}

// A failed write loses nothing: the counts are carried into the next flush.
func TestAccessBatcher_FailedFlushIsRetried(t *testing.T) {
	f := &fakeRecorder{fail: errors.New("database down")}
	b := NewAccessBatcher(f, time.Hour)
	_ = b.RecordAccess(context.Background(), "a")
	if err := b.Flush(context.Background()); err == nil {
		t.Fatal("expected the flush error")
	}
	_ = b.RecordAccess(context.Background(), "a")
	f.mu.Lock()
	f.fail = nil
	f.mu.Unlock()
	if err := b.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.counts()["a"]; got != 2 {
		t.Fatalf("count = %d, want 2", got)
	}
}

func TestAccessBatcher_RunFlushesOnAnIntervalAndCloseFlushesTheRest(t *testing.T) {
	f := &fakeRecorder{}
	b := NewAccessBatcher(f, 20*time.Millisecond)
	b.Start()
	_ = b.RecordAccess(context.Background(), "a")
	deadline := time.After(2 * time.Second)
	for f.counts()["a"] == 0 {
		select {
		case <-deadline:
			t.Fatal("nothing was flushed on the interval")
		case <-time.After(5 * time.Millisecond):
		}
	}
	_ = b.RecordAccess(context.Background(), "b")
	b.Close(context.Background())
	if f.counts()["b"] != 1 {
		t.Fatal("Close did not flush the pending count")
	}
}

func TestAccessBatcher_PassesRecordCacheThrough(t *testing.T) {
	f := &fakeRecorder{}
	b := NewAccessBatcher(f, time.Hour)
	if err := b.RecordCache(context.Background(), "t", "k", registry.Artifact{}, 1, "", "", ""); err != nil || f.caches != 1 {
		t.Fatalf("RecordCache: %v, passed through %d time(s)", err, f.caches)
	}
}
