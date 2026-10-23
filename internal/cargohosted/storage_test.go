package cargohosted_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/cargopackage"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
)

// flakyStore wraps a store and fails writes or reads on demand.
type flakyStore struct {
	storage.Store
	failPut, failGet atomic.Bool
}

var errStorageDown = errors.New("storage is down")

func (f *flakyStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	if f.failPut.Load() {
		return 0, errStorageDown
	}
	return f.Store.Put(ctx, key, r)
}

func (f *flakyStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if f.failGet.Load() {
		return nil, errStorageDown
	}
	return f.Store.Get(ctx, key)
}

type fixedBucket struct{ store storage.Store }

func (f fixedBucket) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return f.store, true, nil
}

func flaky(e *env) *flakyStore {
	f := &flakyStore{Store: e.blobs}
	e.gateway.Buckets = fixedBucket{f}
	return f
}

// A crate is stored at a key derived from its content, under the registry's
// storage prefix and nowhere else.
func TestPublish_ContentAddressedLayout(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		crate := []byte("some crate bytes")
		mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0"), crate: crate})

		sum := sha256.Sum256(crate)
		wantKey := e.hosted + "/cargo/blobs/sha256/" + hex.EncodeToString(sum[:])
		if want := cargopackage.BlobKey(e.hosted, hex.EncodeToString(sum[:])); want != wantKey {
			t.Fatalf("BlobKey = %q, want %q", want, wantKey)
		}
		page, err := e.blobs.ListPrefix(context.Background(), registries.StoragePrefix(e.hosted), "", 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Objects) != 1 || page.Objects[0].Key != wantKey {
			t.Fatalf("objects under the registry prefix = %+v, want exactly %s", page.Objects, wantKey)
		}
		if e.blobs.Len() != 1 {
			t.Fatalf("%d objects in the bucket, want 1: nothing may be stored outside the registry's prefix", e.blobs.Len())
		}
	})
}

// Two versions with the same bytes share one object, and both are served.
func TestPublish_IdenticalBytesShareOneObject(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0"), crate: []byte("same")})
	mustPublish(t, router, publishSpec{meta: meta("right-pad", "1.0.0"), crate: []byte("same")})
	if e.blobs.Len() != 1 {
		t.Fatalf("%d objects stored, want 1", e.blobs.Len())
	}
	for _, name := range []string{"left-pad", "right-pad"} {
		if rec := get(router, hostedURL+"/api/v1/crates/"+name+"/1.0.0/download", "kurra_test"); rec.Body.String() != "same" {
			t.Fatalf("%s serves %q", name, rec.Body.String())
		}
	}
}

// A publish whose storage write fails is a 502 that leaves nothing behind:
// the claim is released, so the same version publishes once storage recovers,
// and the name is not owned by the failed attempt.
func TestPublish_FailedWriteLeavesNothingBehind(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		store := flaky(e)
		store.failPut.Store(true)

		requireCargoError(t, publish(t, router, publishSpec{meta: meta("left-pad", "1.0.0")}), http.StatusBadGateway)
		requireCargoError(t, get(router, hostedURL+"/le/ft/left-pad", "kurra_test"), http.StatusNotFound)
		requireCargoError(t, get(router, hostedURL+"/api/v1/crates/left-pad/1.0.0/download", "kurra_test"), http.StatusNotFound)

		store.failPut.Store(false)
		mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0")})
		requireStatus(t, get(router, hostedURL+"/le/ft/left-pad", "kurra_test"), http.StatusOK)
	})
}

// A storage outage while serving is a 502, not a 404: it must not look like
// the crate was removed. A crate whose object is gone is a 404.
func TestDownload_StorageFailureIsNotAMiss(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0"), crate: []byte("bytes")})

	store := flaky(e)
	store.failGet.Store(true)
	requireCargoError(t, get(router, hostedURL+"/api/v1/crates/left-pad/1.0.0/download", "kurra_test"), http.StatusBadGateway)

	store.failGet.Store(false)
	requireStatus(t, get(router, hostedURL+"/api/v1/crates/left-pad/1.0.0/download", "kurra_test"), http.StatusOK)

	sum := sha256.Sum256([]byte("bytes"))
	if err := e.blobs.Delete(context.Background(), cargopackage.BlobKey(e.hosted, hex.EncodeToString(sum[:]))); err != nil {
		t.Fatal(err)
	}
	requireCargoError(t, get(router, hostedURL+"/api/v1/crates/left-pad/1.0.0/download", "kurra_test"), http.StatusNotFound)
}

// A version removed earlier (it has a tombstone) is never published again, in
// any spelling, and nothing is written for the refused attempt.
func TestPublish_TombstonedVersionIsRefused(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.1.0")})
		e.tombstone("left-pad", "1.0.0")
		before := e.blobs.Len()

		for _, version := range []string{"1.0.0", "1.0.0+rebuilt"} {
			rec := publish(t, router, publishSpec{meta: meta("left-pad", version), crate: []byte("new bytes " + version)})
			if detail := requireCargoError(t, rec, http.StatusConflict); !strings.Contains(detail, "removed") {
				t.Fatalf("publish %s: detail = %q, want it to say the version was removed", version, detail)
			}
		}
		if e.blobs.Len() != before {
			t.Fatal("a refused publish wrote to storage")
		}
		requireCargoError(t, get(router, hostedURL+"/api/v1/crates/left-pad/1.0.0/download", "kurra_test"), http.StatusNotFound)
		// Another version publishes.
		mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.2.0")})
	})
}

// Purging a registry deletes its crate rows through the purge hook; a crate
// of another registry is untouched.
func TestPurgeHook_DeletesTheRegistrysCrates(t *testing.T) {
	e := newEnv(t)
	e.regs.add(registries.Registry{ID: "reg-b", TenantID: "t1", Kind: registries.KindHosted, Slug: "second", DisplayName: "second"})
	router := e.router()
	mustPublish(t, router, publishSpec{meta: meta("left-pad", "1.0.0")})
	mustPublish(t, router, publishSpec{slug: "second", meta: meta("left-pad", "1.0.0")})

	hook := cargopackage.NewPurgeHook(e.packages)
	if err := hook.PurgeRegistry(context.Background(), registries.Registry{ID: hostedID, TenantID: "t1", Ecosystem: ecosystem.Cargo}); err != nil {
		t.Fatal(err)
	}
	requireCargoError(t, get(router, hostedURL+"/le/ft/left-pad", "kurra_test"), http.StatusNotFound)
	requireStatus(t, get(router, "/cargo/second/le/ft/left-pad", "kurra_test"), http.StatusOK)
}
