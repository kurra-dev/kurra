package stagingsweep

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

type fakeTenants []string

func (f fakeTenants) ListSeedCandidateTenants(_ context.Context, after string, limit int) ([]string, error) {
	var out []string
	for _, id := range f {
		if id > after && len(out) < limit {
			out = append(out, id)
		}
	}
	return out, nil
}

type fakeRegistries map[string][]registries.Registry

func (f fakeRegistries) List(_ context.Context, tenantID string, _ registries.ListFilter) (registries.Page, error) {
	return registries.Page{Records: f[tenantID]}, nil
}

type fakeStores map[string]storage.Store

func (f fakeStores) TenantStorage(_ context.Context, tenantID string) (storage.Store, error) {
	s, ok := f[tenantID]
	if !ok {
		return nil, cache.ErrBucketNotConfigured
	}
	return s, nil
}

func put(t *testing.T, s storage.Store, key string) {
	t.Helper()
	if _, err := s.Put(context.Background(), key, bytes.NewBufferString("x")); err != nil {
		t.Fatal(err)
	}
}

func exists(t *testing.T, s storage.Store, key string) bool {
	t.Helper()
	ok, err := s.Exists(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func fixture(t *testing.T) (*Job, *memstore.Store) {
	t.Helper()
	store := memstore.New()
	return &Job{
		Tenants:    fakeTenants{"t1", "t2"},
		Registries: fakeRegistries{"t1": {{ID: "reg-1"}, {ID: "reg-2"}}},
		Stores:     fakeStores{"t1": store},
		MaxAge:     6 * time.Hour,
	}, store
}

// Staged files older than the bound are removed wherever they sit: under a
// registry's prefix or the tenant's own. A recent one may belong to a fetch in
// progress, and anything outside .pending/ is a real object.
func TestSweep_RemovesOldStagedFilesOnly(t *testing.T) {
	job, store := fixture(t)
	put(t, store, "reg-1/.pending/aaaa/npm/x/pkg-1.0.0.tgz")
	put(t, store, "reg-2/.pending/bbbb/npm/x/pkg-2.0.0.tgz")
	put(t, store, "t1/.pending/cccc/npm/x/pkg-3.0.0.tgz")
	put(t, store, "reg-1/u123/npm/x/pkg-1.0.0.tgz")
	put(t, store, "reg-1/.pendingly/real-object")

	job.Now = func() time.Time { return time.Now().Add(7 * time.Hour) }
	res, err := job.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Removed != 3 {
		t.Fatalf("removed %d, want 3: %+v", res.Removed, res)
	}
	for _, key := range []string{"reg-1/.pending/aaaa/npm/x/pkg-1.0.0.tgz", "reg-2/.pending/bbbb/npm/x/pkg-2.0.0.tgz", "t1/.pending/cccc/npm/x/pkg-3.0.0.tgz"} {
		if exists(t, store, key) {
			t.Errorf("%s was not removed", key)
		}
	}
	for _, key := range []string{"reg-1/u123/npm/x/pkg-1.0.0.tgz", "reg-1/.pendingly/real-object"} {
		if !exists(t, store, key) {
			t.Errorf("%s was removed though it is not a staged file", key)
		}
	}
}

func TestSweep_LeavesRecentStagedFiles(t *testing.T) {
	job, store := fixture(t)
	put(t, store, "reg-1/.pending/aaaa/npm/x/pkg-1.0.0.tgz")
	res, err := job.Run(context.Background())
	if err != nil || res.Removed != 0 || !exists(t, store, "reg-1/.pending/aaaa/npm/x/pkg-1.0.0.tgz") {
		t.Fatalf("a fetch in progress was disturbed: %+v, %v", res, err)
	}
}

// A tenant with no bucket has nothing to sweep, and is not a failure.
func TestSweep_ATenantWithoutABucketIsSkipped(t *testing.T) {
	job, _ := fixture(t)
	res, err := job.Run(context.Background())
	if err != nil || res.Failed != 0 || res.Tenants != 2 {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
}

// One tenant failing does not stop the others.
func TestSweep_AFailingTenantDoesNotStopTheRun(t *testing.T) {
	job, store := fixture(t)
	job.Tenants = fakeTenants{"bad", "t1"}
	job.Stores = errorStores{good: fakeStores{"t1": store}}
	put(t, store, "reg-1/.pending/aaaa/x")
	job.Now = func() time.Time { return time.Now().Add(7 * time.Hour) }
	res, err := job.Run(context.Background())
	if err != nil || res.Failed != 1 || res.Removed != 1 {
		t.Fatalf("result = %+v, err = %v; want one failure and one removal", res, err)
	}
}

type errorStores struct{ good fakeStores }

func (e errorStores) TenantStorage(ctx context.Context, id string) (storage.Store, error) {
	if id == "bad" {
		return nil, errors.New("bucket unreachable")
	}
	return e.good.TenantStorage(ctx, id)
}
