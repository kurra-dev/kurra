package composerhosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/composerpackage"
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

type noBucket struct{}

func (noBucket) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return nil, false, nil
}

func flaky(e *env) *flakyStore {
	f := &flakyStore{Store: e.blobs}
	e.gateway.Buckets = fixedBucket{f}
	return f
}

// A package zip is stored at a key derived from its content, under the
// registry's storage prefix and nowhere else.
func TestUpload_ContentAddressedLayout(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := pkgZip(t, "acme/widgets")
		e.mustUpload(t, router, "1.0.0", zipBytes)

		sum := sha256.Sum256(zipBytes)
		digest := hex.EncodeToString(sum[:])
		wantKey := e.hosted + "/composer/blobs/sha256/" + digest
		if got := composerpackage.BlobKey(e.hosted, digest); got != wantKey {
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

		// The same bytes under another version share the object.
		e.mustUpload(t, router, "1.0.1", zipBytes)
		if e.blobs.Len() != 1 {
			t.Fatalf("%d objects in the bucket, want 1 for identical content", e.blobs.Len())
		}
	})
}

// The same bytes in two registries use each registry's own prefix, so
// purging one never deletes the other's content.
func TestUpload_SameBytesInTwoRegistriesUseOwnPrefixes(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := pkgZip(t, "acme/widgets")
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.0", zipBytes), http.StatusCreated)
		requireStatus(t, e.upload(t, router, e.second, "1.0.0", zipBytes), http.StatusCreated)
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
		zipBytes := pkgZip(t, "acme/widgets")

		store.failPut.Store(true)
		rec := e.upload(t, router, e.hosted, "1.0.0", zipBytes)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("upload with storage down: status = %d, want 500, body = %s", rec.Code, rec.Body.String())
		}
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test"), http.StatusNotFound)
		requireStatus(t, get(router, composerPath(hostedSlug, "files/acme/widgets/1.0.0/"+noSuchRef+".zip"), "kurra_test"), http.StatusNotFound)

		store.failPut.Store(false)
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.0", zipBytes), http.StatusCreated)
		rec = get(router, e.zipPath(t, router, "acme/widgets", "1.0.0"), "kurra_test")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), zipBytes) {
			t.Fatal("the retried upload is not served")
		}
	})
}

// A storage failure on download is a 502, not a 404 that Composer would answer
// by asking the next repository.
func TestServeZip_StorageFailureIs502(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		store := flaky(e)
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))

		zipPath := e.zipPath(t, router, "acme/widgets", "1.0.0")
		store.failGet.Store(true)
		requireStatus(t, get(router, zipPath, "kurra_test"), http.StatusBadGateway)
		// The p2 document comes from the database and does not need storage.
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test"), http.StatusOK)
	})
}

// A ready version whose object is missing is damage, answered as an error and
// not as an absent package.
func TestServeZip_MissingObjectIs502(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		zipBytes := pkgZip(t, "acme/widgets")
		e.mustUpload(t, router, "1.0.0", zipBytes)
		sum := sha256.Sum256(zipBytes)
		if err := e.blobs.Delete(context.Background(), composerpackage.BlobKey(e.hosted, hex.EncodeToString(sum[:]))); err != nil {
			t.Fatal(err)
		}
		requireStatus(t, get(router, e.zipPath(t, router, "acme/widgets", "1.0.0"), "kurra_test"), http.StatusBadGateway)
	})
}

// A tenant with no storage bucket gets a clear failure on upload and nothing
// is published.
func TestUpload_NoBucket(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.gateway.Buckets = noBucket{}
		rec := e.upload(t, router, e.hosted, "1.0.0", pkgZip(t, "acme/widgets"))
		if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage configured") {
			t.Fatalf("upload without a bucket: status = %d, body = %q, want 424 naming the missing bucket", rec.Code, rec.Body.String())
		}
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test"), http.StatusNotFound)
	})
}
