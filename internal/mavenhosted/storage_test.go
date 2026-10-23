package mavenhosted_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/mavenpackage"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
)

// flakyStore wraps a store and fails writes or reads on demand, and can hold a
// write until released.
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
	f.gate = nil // only the next write is held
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

// A file is stored at a key derived from its content, under the registry's
// storage prefix and nowhere else; identical bytes in one registry share one
// object.
func TestStorage_ContentAddressedLayout(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.jar"), []byte("same-bytes"))
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0-sources.jar"), []byte("same-bytes"))
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.pom"), []byte("<project/>"))

		_, _, digest, _ := sums([]byte("same-bytes"))
		wantKey := e.hosted + "/maven/blobs/sha256/" + digest
		if got := mavenpackage.BlobKey(e.hosted, digest); got != wantKey {
			t.Fatalf("BlobKey = %q, want %q", got, wantKey)
		}
		page, err := e.blobs.ListPrefix(context.Background(), registries.StoragePrefix(e.hosted), "", 100)
		if err != nil {
			t.Fatal(err)
		}
		keys := map[string]bool{}
		for _, o := range page.Objects {
			keys[o.Key] = true
		}
		if len(keys) != 2 || !keys[wantKey] {
			t.Fatalf("objects under the registry prefix = %v, want the shared object and the pom", keys)
		}
		if e.blobs.Len() != 2 {
			t.Fatalf("%d objects in the bucket, want 2: nothing may be stored outside the registry's prefix", e.blobs.Len())
		}
	})
}

// The same bytes in two registries use each registry's own prefix, so purging
// one never deletes the other's content.
func TestStorage_SameBytesInTwoRegistriesUseOwnPrefixes(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		path := filePath("1.0.0", "billing-1.0.0.jar")
		requireStatus(t, put(router, hostedURL+"/"+path, tokenA, []byte("bytes")), http.StatusCreated)
		requireStatus(t, put(router, "/maven/"+secondSlug+"/"+path, tokenA, []byte("bytes")), http.StatusCreated)
		if e.blobs.Len() != 2 {
			t.Fatalf("%d objects in the bucket, want one per registry", e.blobs.Len())
		}
	})
}

// A failed write releases the claim: nothing is held, nothing is served and the
// same file deploys once storage is back.
func TestStorage_FailedWriteReleasesClaim(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		store := flaky(e)
		path := filePath("1.0.0", "billing-1.0.0.jar")

		store.failPut.Store(true)
		requireStatus(t, put(router, hostedURL+"/"+path, tokenA, []byte("jar")), http.StatusBadGateway)
		// The version is gone with it: another principal is not locked out.
		store.failPut.Store(false)
		requireStatus(t, put(router, hostedURL+"/"+path, tokenB, []byte("jar")), http.StatusCreated)
		requireStatus(t, put(router, hostedURL+"/"+gaDir+"maven-metadata.xml", tokenB, artifactMetadata("1.0.0")), http.StatusCreated)
		if got := get(router, hostedURL+"/"+path).Body.String(); got != "jar" {
			t.Fatalf("jar = %q", got)
		}
	})
}

// A failed write of a second file keeps the first and the version staged.
func TestStorage_FailedWriteKeepsTheRestOfTheVersion(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		store := flaky(e)
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.pom"), []byte("<project/>"))
		store.failPut.Store(true)
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("jar")), http.StatusBadGateway)
		store.failPut.Store(false)
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.jar"), []byte("jar"))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.pom")), http.StatusOK)
	})
}

// A storage failure on download is a 502, not a 404 that Maven would read as
// "not in this repository" and move on to the next one.
func TestServe_StorageFailureIs502(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		store := flaky(e)
		deployRelease(t, router, "1.0.0")

		store.failGet.Store(true)
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusBadGateway)
		// Checksums, HEAD and metadata come from the database.
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar.sha1")), http.StatusOK)
		requireStatus(t, request(router, http.MethodHead, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, nil, nil), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/"+gaDir+"maven-metadata.xml"), http.StatusOK)
	})
}

// A ready file whose object is missing is damage, answered as an error and not
// as an absent file.
func TestServe_MissingObjectIs502(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		_, _, digest, _ := sums([]byte("jar-1.0.0"))
		if err := e.blobs.Delete(context.Background(), mavenpackage.BlobKey(e.hosted, digest)); err != nil {
			t.Fatal(err)
		}
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusBadGateway)
	})
}

// A tenant with no storage bucket gets a clear failure on deploy and nothing is
// deployed.
func TestStorage_NoBucket(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		e.gateway.Buckets = noBucket{}
		rec := put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("jar"))
		if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage configured") {
			t.Fatalf("deploy without a bucket: status = %d, body = %q, want 424 naming the missing bucket", rec.Code, rec.Body.String())
		}
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar")), http.StatusNotFound)
		e.gateway.Buckets = fixedBucket{e.blobs}
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenB, []byte("jar")), http.StatusCreated)
	})
}

// While a deploy holds the claim on a file, another deploy of it is refused with
// a 503 and Retry-After before it touches storage; a commit that arrives
// meanwhile waits and the version becomes available when the last file lands.
func TestPut_PendingClaimAndCommitWaiting(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		store := flaky(e)
		mustPut(t, router, filePath("1.0.0", "billing-1.0.0.pom"), []byte("<project/>"))
		jar := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.jar")

		entered, release := store.hold()
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- put(router, jar, tokenA, []byte("jar")) }()
		<-entered

		rec := put(router, jar, tokenA, []byte("jar"))
		requireStatus(t, rec, http.StatusServiceUnavailable)
		if rec.Header().Get("Retry-After") == "" {
			t.Error("the refusal has no Retry-After")
		}

		rec = put(router, hostedURL+"/"+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0"))
		requireStatus(t, rec, http.StatusCreated)
		if !strings.Contains(rec.Body.String(), "becomes available when its files finish uploading: 1.0.0") {
			t.Errorf("metadata body = %q", rec.Body.String())
		}
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.pom")), http.StatusNotFound)

		release()
		requireStatus(t, <-done, http.StatusCreated)
		requireStatus(t, get(router, jar), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.pom")), http.StatusOK)
		if doc := readMetadata(t, router, gaDir+"maven-metadata.xml"); len(doc.Versioning.Versions) != 1 {
			t.Fatalf("versions = %v", doc.Versioning.Versions)
		}
	})
}

// An unfinished claim that outlives the grace period is taken over, so a
// crashed upload does not block its path for good.
func TestPut_StaleClaimIsTakenOver(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.handler.ClaimGrace = 30 * time.Millisecond
		router := e.router()
		store := flaky(e)
		jar := hostedURL + "/" + filePath("1.0.0", "billing-1.0.0.jar")

		entered, release := store.hold()
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- put(router, jar, tokenA, []byte("jar")) }()
		<-entered
		waitFor(t, func() bool {
			return put(router, jar, tokenA, []byte("jar")).Code != http.StatusServiceUnavailable
		})
		// The abandoned writer finally finishes and finds its claim gone.
		release()
		if rec := <-done; rec.Code != http.StatusServiceUnavailable && rec.Code != http.StatusCreated {
			t.Fatalf("the slow writer: status = %d", rec.Code)
		}
	})
}

// Temporary files of a deploy are removed whatever the outcome.
func TestPut_TempFilesRemoved(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		dir := t.TempDir()
		t.Setenv("TMPDIR", dir)
		router := e.router()
		deployRelease(t, router, "1.0.0")
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("rebuilt")), http.StatusConflict)
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar.sha1"), tokenA, []byte("zz")), http.StatusBadRequest)
		requireStatus(t, put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0-x.jar"), tokenReader, []byte("x")), http.StatusForbidden)
		e.handler.MaxDeployBytes = 4
		requireStatus(t, put(router, hostedURL+"/"+filePath("2.0.0", "billing-2.0.0.jar"), tokenA, []byte("too large")), http.StatusRequestEntityTooLarge)
		e.handler.MaxDeployBytes = 0
		flaky(e).failPut.Store(true)
		requireStatus(t, put(router, hostedURL+"/"+filePath("3.0.0", "billing-3.0.0.jar"), tokenA, []byte("x")), http.StatusBadGateway)

		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("%d temporary files left behind", len(entries))
		}
	})
}

// Deploys of different files of one new version, and of many new artifacts, all
// succeed at once: no 502 and no lost row, whichever store arbitrates.
func TestPut_ConcurrentDeploys(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const n = 16
		var wg sync.WaitGroup
		codes := make(chan string, 2*n)
		for i := 0; i < n; i++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				rec := put(router, hostedURL+"/"+filePath("1.0.0", fmt.Sprintf("billing-1.0.0-c%d.jar", i)), tokenA, []byte(fmt.Sprintf("file-%d", i)))
				codes <- fmt.Sprintf("version file %d: %d %s", i, rec.Code, rec.Body.String())
			}()
			go func() {
				defer wg.Done()
				path := fmt.Sprintf("com/acme/lib%d/1.0/lib%d-1.0.jar", i, i)
				rec := put(router, hostedURL+"/"+path, tokenA, []byte("lib"))
				codes <- fmt.Sprintf("new artifact %d: %d %s", i, rec.Code, rec.Body.String())
			}()
		}
		wg.Wait()
		close(codes)
		for c := range codes {
			if !strings.Contains(c, ": 201 ") {
				t.Errorf("a concurrent deploy failed: %s", c)
			}
		}
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0.0"))
		for i := 0; i < n; i++ {
			rec := get(router, hostedURL+"/"+filePath("1.0.0", fmt.Sprintf("billing-1.0.0-c%d.jar", i)))
			if rec.Code != http.StatusOK || rec.Body.String() != fmt.Sprintf("file-%d", i) {
				t.Fatalf("file %d: status = %d, body = %q", i, rec.Code, rec.Body.String())
			}
		}
	})
}

// Two principals racing one version: exactly one holds it.
func TestPut_TwoPrincipalsRacingOneVersion(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		var wg sync.WaitGroup
		results := make(chan int, 2)
		for _, token := range []string{tokenA, tokenB} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results <- put(router, hostedURL+"/"+filePath("1.0.0", "billing-1.0.0.jar"), token, []byte("jar-"+token)).Code
			}()
		}
		wg.Wait()
		close(results)
		created, conflicts := 0, 0
		for c := range results {
			switch c {
			case http.StatusCreated:
				created++
			case http.StatusConflict:
				conflicts++
			}
		}
		if created != 1 || conflicts != 1 {
			t.Fatalf("created = %d, conflicts = %d, want one winner and one 409", created, conflicts)
		}
	})
}

// Purging a registry deletes its rows through the purge hook and leaves another
// registry's alone.
func TestPurgeHook_DeletesTheRegistrysRows(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		deployRelease(t, router, "1.0.0")
		second := "/maven/" + secondSlug + "/"
		requireStatus(t, put(router, second+filePath("1.0.0", "billing-1.0.0.jar"), tokenA, []byte("other")), http.StatusCreated)
		requireStatus(t, put(router, second+gaDir+"maven-metadata.xml", tokenA, artifactMetadata("1.0.0")), http.StatusCreated)

		hook := mavenpackage.NewPurgeHook(e.packages)
		if err := hook.PurgeRegistry(context.Background(), registries.Registry{ID: e.hosted, TenantID: e.tenant, Ecosystem: ecosystem.Maven}); err != nil {
			t.Fatalf("PurgeRegistry: %v", err)
		}
		if _, err := e.packages.GetPackage(context.Background(), e.tenant, e.hosted, groupID, artifact); !errors.Is(err, mavenpackage.ErrNotFound) {
			t.Fatalf("GetPackage after the purge: %v", err)
		}
		if _, err := e.packages.GetPackage(context.Background(), e.tenant, e.second, groupID, artifact); err != nil {
			t.Fatalf("the other registry was touched: %v", err)
		}
		if got := get(router, second+filePath("1.0.0", "billing-1.0.0.jar")).Body.String(); got != "other" {
			t.Fatalf("the other registry serves %q", got)
		}
	})
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}
