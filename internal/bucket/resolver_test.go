package bucket

import (
	"context"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/storage"
)

// lookupCountingStore answers ResolveBucket with its current row and counts
// the lookups; every other Store method is unused here.
type lookupCountingStore struct {
	Store
	row     ResolvedBucket
	lookups int
}

func (s *lookupCountingStore) ResolveBucket(context.Context, string) (ResolvedBucket, error) {
	s.lookups++
	return s.row, nil
}

func TestResolver_InvalidateAppliesAChangedConfigAtOnce(t *testing.T) {
	var built []ResolvedBucket
	restore := newStore
	newStore = func(_ context.Context, _ STSSource, _ time.Duration, b ResolvedBucket) (storage.Store, error) {
		built = append(built, b)
		return &countingFakeStore{n: len(built)}, nil
	}
	t.Cleanup(func() { newStore = restore })

	store := &lookupCountingStore{row: ResolvedBucket{Bucket: Bucket{TenantID: "t1", Name: "b", PublicEndpoint: "https://storage.example.com"}}}
	r := NewResolver(store, NewClientCache(nil, time.Minute))
	ctx := context.Background()

	if _, ok, err := r.ResolveStore(ctx, "t1"); err != nil || !ok {
		t.Fatalf("ResolveStore = ok %v, err %v", ok, err)
	}
	store.row.PublicEndpoint = "https://other.example.com"
	if _, _, err := r.ResolveStore(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if store.lookups != 1 || len(built) != 1 {
		t.Fatalf("lookups = %d, built = %d: a second request within the cache TTL should use the cached row", store.lookups, len(built))
	}

	r.Invalidate("t1")
	if _, _, err := r.ResolveStore(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if store.lookups != 2 {
		t.Fatalf("lookups = %d after Invalidate, want 2", store.lookups)
	}
	if len(built) != 2 || built[1].PublicEndpoint != "https://other.example.com" {
		t.Fatalf("built = %+v, want a second store for the changed public endpoint", built)
	}
}
