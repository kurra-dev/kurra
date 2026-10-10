package catalog

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// A flush of many objects is written in bounded statements, not one that holds
// the table's rows for as long as it takes to update them all.
func TestAccessBatcher_FlushWritesInBoundedChunks(t *testing.T) {
	f := &fakeRecorder{}
	b := NewAccessBatcher(f, time.Hour)
	const keys = 12_000
	for i := range keys {
		_ = b.RecordAccess(context.Background(), fmt.Sprint("k", i))
	}
	if err := b.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, batch := range f.batches {
		if len(batch) > accessFlushChunk {
			t.Fatalf("a statement carried %d rows, over the %d bound", len(batch), accessFlushChunk)
		}
		total += len(batch)
	}
	if total != keys || len(f.batches) < 3 {
		t.Fatalf("wrote %d rows in %d statements, want %d rows in at least 3", total, len(f.batches), keys)
	}
}

// When one chunk fails, what was not written is kept for the next flush, and
// what was written is not written twice.
func TestAccessBatcher_AFailedChunkKeepsTheUnwrittenCounts(t *testing.T) {
	f := &fakeRecorder{failAfter: 1}
	b := NewAccessBatcher(f, time.Hour)
	const keys = 3 * accessFlushChunk
	for i := range keys {
		_ = b.RecordAccess(context.Background(), fmt.Sprint("k", i))
		_ = b.RecordAccess(context.Background(), fmt.Sprint("k", i))
	}
	if err := b.Flush(context.Background()); err == nil {
		t.Fatal("expected the second chunk to fail")
	}
	f.mu.Lock()
	f.failAfter = 0
	f.mu.Unlock()
	if err := b.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	counts := f.counts()
	if len(counts) != keys {
		t.Fatalf("%d keys written, want %d", len(counts), keys)
	}
	for k, n := range counts {
		if n != 2 {
			t.Fatalf("%s counted %d times, want 2 (lost or doubled across the failure)", k, n)
		}
	}
}

// Past the bound new objects are dropped rather than growing memory.
func TestAccessBatcher_PendingObjectsAreBounded(t *testing.T) {
	b := NewAccessBatcher(&fakeRecorder{}, time.Hour)
	for i := range maxPendingAccesses + 1000 {
		_ = b.RecordAccess(context.Background(), fmt.Sprint("k", i))
	}
	if n := b.pending.Len(); n > maxPendingAccesses {
		t.Fatalf("%d pending, bound %d", n, maxPendingAccesses)
	}
	// An object already counted keeps counting at the bound.
	_ = b.RecordAccess(context.Background(), "k0")
	_ = b.Flush(context.Background())
}
