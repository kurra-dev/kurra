package nugethosted_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
)

// flakyStore wraps a store and fails writes or reads on demand, and can hold
// a write until released.
type flakyStore struct {
	storage.Store
	failPut, failGet atomic.Bool

	mu      sync.Mutex
	gate    chan struct{} // when set, Put waits on it
	entered chan struct{} // closed when a Put reaches the gate
}

var errStorageDown = errors.New("storage is down")

func (f *flakyStore) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	if f.failPut.Load() {
		return 0, errStorageDown
	}
	f.mu.Lock()
	gate, entered := f.gate, f.entered
	f.mu.Unlock()
	if gate != nil {
		close(entered)
		<-gate
	}
	return f.Store.Put(ctx, key, r)
}

func (f *flakyStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if f.failGet.Load() {
		return nil, errStorageDown
	}
	return f.Store.Get(ctx, key)
}

// hold makes the next Put wait until release is called.
func (f *flakyStore) hold() (entered <-chan struct{}, release func()) {
	gate, enteredCh := make(chan struct{}), make(chan struct{})
	f.mu.Lock()
	f.gate, f.entered = gate, enteredCh
	f.mu.Unlock()
	return enteredCh, func() {
		f.mu.Lock()
		f.gate = nil
		f.mu.Unlock()
		close(gate)
	}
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

// A package is stored at a key derived from its content, under the registry's
// storage prefix and nowhere else.
func TestPush_ContentAddressedLayout(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		nupkg := simple(t, "Acme.Widgets", "1.0.0")
		mustPush(t, router, nupkg)

		sum := sha256.Sum256(nupkg)
		digest := hex.EncodeToString(sum[:])
		wantKey := e.hosted + "/nuget/blobs/sha256/" + digest
		if got := nugetpackage.BlobKey(e.hosted, digest); got != wantKey {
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

// The same bytes in two registries use each registry's own prefix, so purging
// one never deletes the other's content.
func TestPush_SameBytesInTwoRegistriesUseOwnPrefixes(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		nupkg := simple(t, "Acme.Widgets", "1.0.0")
		requireStatus(t, push(router, hostedURL, nupkg, t), http.StatusCreated)
		requireStatus(t, push(router, "/nuget/"+otherSlug, nupkg, t), http.StatusCreated)
		if e.blobs.Len() != 2 {
			t.Fatalf("%d objects in the bucket, want one per registry", e.blobs.Len())
		}
	})
}

// A failed write releases the claim: nothing is listed, the id is not held,
// and the same version pushes once storage is back.
func TestPush_FailedStorageWriteReleasesClaim(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		store := flaky(e)
		nupkg := simple(t, "Acme.Widgets", "1.0.0")

		store.failPut.Store(true)
		rec := push(router, hostedURL, nupkg, t)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("push with storage down: status = %d, want 502, body = %s", rec.Code, rec.Body.String())
		}
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json"), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg"), http.StatusNotFound)

		store.failPut.Store(false)
		requireStatus(t, push(router, hostedURL, nupkg, t), http.StatusCreated)
		rec = get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), nupkg) {
			t.Fatal("the retried push is not served")
		}
	})
}

// A storage failure on download is a 502, not a 404 that NuGet would read as
// "not in this source" and move on.
func TestServePackage_StorageFailureIs502(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		store := flaky(e)
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))

		store.failGet.Store(true)
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg"), http.StatusBadGateway)
		// The nuspec and the version list come from the database.
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.nuspec"), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json"), http.StatusOK)
	})
}

// A ready version whose object is missing is damage, answered as an error and
// not as an absent package.
func TestServePackage_MissingObjectIs502(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		nupkg := simple(t, "Acme.Widgets", "1.0.0")
		mustPush(t, router, nupkg)
		sum := sha256.Sum256(nupkg)
		if err := e.blobs.Delete(context.Background(), nugetpackage.BlobKey(e.hosted, hex.EncodeToString(sum[:]))); err != nil {
			t.Fatal(err)
		}
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/1.0.0/acme.widgets.1.0.0.nupkg"), http.StatusBadGateway)
	})
}

// A tenant with no storage bucket gets a clear failure on push and nothing is
// published.
func TestPush_NoBucket(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.gateway.Buckets = noBucket{}
		rec := push(router, hostedURL, simple(t, "Acme.Widgets", "1.0.0"), t)
		if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage bucket configured") {
			t.Fatalf("push without a bucket: status = %d, body = %q, want 424 naming the missing bucket", rec.Code, rec.Body.String())
		}
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json"), http.StatusNotFound)
	})
}

// While a push holds the claim on a version, another push of it is refused
// with a 503 (not a 409, which --skip-duplicate would take for success) before
// it touches storage, and nothing is served until the first one finishes.
func TestPush_PendingClaimIs503(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		store := flaky(e)
		entered, release := store.hold()

		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- push(router, hostedURL, simple(t, "Acme.Widgets", "1.0.0"), t) }()
		<-entered

		rec := push(router, hostedURL, simple(t, "ACME.WIDGETS", "1.0"), t)
		requireStatus(t, rec, http.StatusServiceUnavailable)
		if rec.Header().Get("Retry-After") == "" {
			t.Error("the refusal has no Retry-After")
		}
		requireStatus(t, get(router, hostedURL+"/v3-flatcontainer/acme.widgets/index.json"), http.StatusNotFound)
		// Another version of the package is not held up.
		release()
		requireStatus(t, <-done, http.StatusCreated)
		requireStatus(t, push(router, hostedURL, simple(t, "Acme.Widgets", "1.0.0"), t), http.StatusConflict)
	})
}

// Temporary files of a push are removed whatever the outcome.
func TestPush_TempFilesRemoved(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		dir := t.TempDir()
		t.Setenv("TMPDIR", dir)
		router := e.router()
		mustPush(t, router, simple(t, "Acme.Widgets", "1.0.0"))
		requireStatus(t, push(router, hostedURL, simple(t, "Acme.Widgets", "1.0.0"), t), http.StatusConflict)
		requireStatus(t, push(router, hostedURL, []byte("not a zip"), t), http.StatusBadRequest)
		flaky(e).failPut.Store(true)
		requireStatus(t, push(router, hostedURL, simple(t, "Acme.Widgets", "2.0.0"), t), http.StatusBadGateway)

		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("%d temporary files left behind", len(entries))
		}
	})
}
