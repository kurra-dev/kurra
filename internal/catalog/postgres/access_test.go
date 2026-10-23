package postgres_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/catalog"
)

// Every hit recorded by many goroutines at once is counted, once, after the
// batcher flushes: the batching loses nothing it was not told it may.
func TestAccessBatcher_CountsEveryHitUnderConcurrency(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenant := newTenant(t, orgStore, tenancyStore)
	ecosystem := "npm-" + uniqueSlug("eco")
	seedCached(t, store, tenant, ecosystem, "popular", "1.0.0")
	key := tenant + "/" + ecosystem + "/popular/1.0.0"

	batcher := catalog.NewAccessBatcher(store, 20*time.Millisecond)
	batcher.Start()
	const goroutines, perGoroutine = 32, 500
	var wg sync.WaitGroup
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range perGoroutine {
				_ = batcher.RecordAccess(ctx, key)
			}
		}()
	}
	wg.Wait()
	batcher.Close(context.Background())

	page, err := store.List(ctx, tenant, catalog.ListFilter{Ecosystem: ecosystem})
	if err != nil || len(page.Records) != 1 {
		t.Fatalf("List = %+v, %v", page.Records, err)
	}
	// Seeding counted one download.
	if got, want := page.Records[0].DownloadCount, int64(1+goroutines*perGoroutine); got != want {
		t.Fatalf("download_count = %d, want %d", got, want)
	}
}

func TestStoredDigest(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenant := newTenant(t, orgStore, tenancyStore)
	ecosystem := "npm-" + uniqueSlug("eco")
	seedCached(t, store, tenant, ecosystem, "alpha", "1.0.0")

	sum, found, err := store.StoredDigest(ctx, tenant+"/"+ecosystem+"/alpha/1.0.0")
	if err != nil || !found || sum != "sha256deadbeef" {
		t.Fatalf("StoredDigest = %q, %v, %v; want the seeded digest", sum, found, err)
	}
	if _, found, err := store.StoredDigest(ctx, "no/such/key"); err != nil || found {
		t.Fatalf("unknown key: found = %v, err = %v", found, err)
	}
}

// One statement bumps every object's count and last-access time, adds to what
// is already there, never moves a time backwards and ignores unknown keys.
func TestRecordAccessBatch(t *testing.T) {
	store, orgStore, tenancyStore := connectAndMigrate(t)
	ctx := context.Background()
	tenant := newTenant(t, orgStore, tenancyStore)
	ecosystem := "npm-" + uniqueSlug("eco")
	seedCached(t, store, tenant, ecosystem, "alpha", "1.0.0")
	seedCached(t, store, tenant, ecosystem, "beta", "1.0.0")

	later := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	err := store.RecordAccessBatch(ctx, []catalog.AccessCount{
		{StorageKey: tenant + "/" + ecosystem + "/alpha/1.0.0", Count: 5, At: later},
		{StorageKey: tenant + "/" + ecosystem + "/beta/1.0.0", Count: 2, At: time.Now().Add(-time.Hour)},
		{StorageKey: "no/such/key", Count: 9, At: later},
	})
	if err != nil {
		t.Fatalf("RecordAccessBatch: %v", err)
	}
	if err := store.RecordAccessBatch(ctx, nil); err != nil {
		t.Fatalf("empty batch: %v", err)
	}

	page, err := store.List(ctx, tenant, catalog.ListFilter{Ecosystem: ecosystem})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]catalog.Record{}
	for _, a := range page.Records {
		got[a.Name] = a
	}
	// Seeding counted one download each.
	if a := got["alpha"]; a.DownloadCount != 6 || !a.LastAccessedAt.Equal(later) {
		t.Errorf("alpha: count %d, last accessed %v; want 6 and %v", a.DownloadCount, a.LastAccessedAt, later)
	}
	if b := got["beta"]; b.DownloadCount != 3 || b.LastAccessedAt.Before(time.Now().Add(-time.Minute)) {
		t.Errorf("beta: count %d, last accessed %v; want 3 and a time that did not move backwards", b.DownloadCount, b.LastAccessedAt)
	}
}
