package gomodhosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/gomodpackage"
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

// A module zip is stored at a key derived from its content, under the
// registry's storage prefix and nowhere else.
func TestUpload_ContentAddressedLayout(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")
		e.mustUpload(t, router, testModule, "v1.0.0", zipBytes)

		sum := sha256.Sum256(zipBytes)
		digest := hex.EncodeToString(sum[:])
		wantKey := e.hosted + "/go/blobs/sha256/" + digest
		if got := gomodpackage.BlobKey(e.hosted, digest); got != wantKey {
			t.Fatalf("BlobKey = %q, want %q", got, wantKey)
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

// Two versions with the same bytes would share one object; a module zip names
// its own version in every path, so identical bytes only occur across
// registries, and each keeps its object under its own prefix.
func TestUpload_SameBytesInTwoRegistriesUseOwnPrefixes(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")
		requireStatus(t, e.upload(t, router, e.hosted, testModule, "v1.0.0", zipBytes), http.StatusCreated)
		requireStatus(t, e.upload(t, router, e.second, testModule, "v1.0.0", zipBytes), http.StatusCreated)
		if e.blobs.Len() != 2 {
			t.Fatalf("%d objects in the bucket, want one per registry", e.blobs.Len())
		}
	})
}

// A failed zip write releases the claim: nothing is listed, the name is not
// held, and the same version uploads once storage is back.
func TestUpload_FailedStorageWriteReleasesClaim(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		store := flaky(e)
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")

		store.failPut.Store(true)
		rec := e.upload(t, router, e.hosted, testModule, "v1.0.0", zipBytes)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("upload with storage down: status = %d, want 500, body = %s", rec.Code, rec.Body.String())
		}
		requireStatus(t, get(router, goPath(hostedSlug, testModule+"/@v/list")), http.StatusNotFound)
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.info")), http.StatusNotFound)

		store.failPut.Store(false)
		requireStatus(t, e.upload(t, router, e.hosted, testModule, "v1.0.0", zipBytes), http.StatusCreated)
		rec = get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip"))
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), zipBytes) {
			t.Fatal("the retried upload is not served")
		}
	})
}

// A storage failure on download is a 502, not a 404 that the go command
// would answer by asking the next proxy.
func TestServeZip_StorageFailureIs502(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		store := flaky(e)
		e.mustUpload(t, router, testModule, "v1.0.0", buildModuleZip(t, testModule, "v1.0.0"))

		store.failGet.Store(true)
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusBadGateway)
		// .info and .mod come from the database and do not need storage.
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.mod")), http.StatusOK)
	})
}

// A ready version whose object is missing is damage, answered as an error
// and not as an absent module.
func TestServeZip_MissingObjectIs502(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := buildModuleZip(t, testModule, "v1.0.0")
		e.mustUpload(t, router, testModule, "v1.0.0", zipBytes)
		sum := sha256.Sum256(zipBytes)
		if err := e.blobs.Delete(context.Background(), gomodpackage.BlobKey(e.hosted, hex.EncodeToString(sum[:]))); err != nil {
			t.Fatal(err)
		}
		requireStatus(t, get(router, moduleURL(hostedSlug, testModule, "v1.0.0.zip")), http.StatusBadGateway)
	})
}
