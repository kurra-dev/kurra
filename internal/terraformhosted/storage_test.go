package terraformhosted_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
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

type noBucketResolver struct{}

func (noBucketResolver) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return nil, false, nil
}

// rebuildAdmin builds the admin router again, for a test that changed a
// handler limit, which routes read when they are registered.
func rebuildAdmin(e *env) http.Handler { return api.NewRouter(e.deps) }

// A module archive is stored at a key derived from its content, under the
// registry's storage prefix and nowhere else.
func TestModule_ContentAddressedLayout(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := moduleArchive(t, "layout")
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", archive)

		wantKey := e.hosted.ID + "/terraform/blobs/sha256/" + sha256Hex(archive)
		if got := terraformpackage.BlobKey(e.hosted.ID, sha256Hex(archive)); got != wantKey {
			t.Fatalf("BlobKey = %q, want %q", got, wantKey)
		}
		page, err := e.blobs.ListPrefix(context.Background(), registries.StoragePrefix(e.hosted.ID), "", 100)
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

// The same bytes in two registries are two objects, one per registry prefix.
func TestModule_SameBytesInTwoRegistriesUseOwnPrefixes(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := moduleArchive(t, "shared")
		requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", archive), http.StatusCreated)
		requireStatus(t, e.uploadModule(t, e.second.ID, nsAcme, modVPC, sysAWS, "1.0.0", archive), http.StatusCreated)
		if e.blobs.Len() != 2 {
			t.Fatalf("%d objects in the bucket, want one per registry", e.blobs.Len())
		}
	})
}

// A failed write releases the claim: nothing is listed, the address is not
// held, and the same version uploads once storage is back.
func TestModule_FailedStorageWriteReleasesClaim(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		store := flaky(e)
		archive := moduleArchive(t, "retry")

		store.failPut.Store(true)
		if rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", archive); rec.Code != http.StatusInternalServerError {
			t.Fatalf("upload with storage down: status = %d, want 500, body = %s", rec.Code, rec.Body.String())
		}
		requireStatus(t, e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusNotFound)

		store.failPut.Store(false)
		requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", archive), http.StatusCreated)
		rec := e.get(e.hosted, archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0"), "")
		requireStatus(t, rec, http.StatusOK)
		if !bytes.Equal(rec.Body.Bytes(), archive) {
			t.Fatal("the retried upload is not served")
		}
	})
}

// A storage failure on download is a 502, never a 404 that would read as "this
// release does not exist", and the metadata, which lives in the database, does
// not need storage.
func TestModule_StorageFailureOnDownloadIs502(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		store := flaky(e)
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "v"))
		loc := archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0")

		store.failGet.Store(true)
		requireStatus(t, e.get(e.hosted, loc, ""), http.StatusBadGateway)
		requireStatus(t, e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusOK)
	})
}

// A ready version whose object is missing is damage, answered as an error and
// not as an absent module.
func TestModule_MissingObjectIs502(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		archive := moduleArchive(t, "v")
		e.mustUploadModule(t, nsAcme, modVPC, sysAWS, "1.0.0", archive)
		if err := e.blobs.Delete(context.Background(), terraformpackage.BlobKey(e.hosted.ID, sha256Hex(archive))); err != nil {
			t.Fatal(err)
		}
		requireStatus(t, e.get(e.hosted, archiveLocation(t, e, e.hosted, nsAcme, modVPC, sysAWS, "1.0.0"), ""), http.StatusBadGateway)
	})
}

// A tenant with no bucket gets a clear error and leaves no claim behind.
func TestModule_NoBucketIs424WithMessage(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.gateway.Buckets = noBucketResolver{}
		rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "v"))
		if rec.Code != http.StatusFailedDependency || !strings.Contains(rec.Body.String(), "no storage bucket configured") {
			t.Fatalf("upload without a bucket: status = %d, body = %q, want 424 naming the missing bucket", rec.Code, rec.Body.String())
		}
		requireStatus(t, e.get(e.hosted, versionsPath(nsAcme, modVPC, sysAWS), tokenOwner), http.StatusNotFound)
	})
}

// The archive is bounded by Content-Length and as bytes arrive: an oversize
// archive is a 413 whichever way its size is told, and leaves nothing behind.
func TestModule_SizeLimit(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.handler.MaxUploadBytes = 2048
		e.admin = rebuildAdmin(e)

		small := moduleArchive(t, "small")
		requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", small), http.StatusCreated)

		big := buildArchive(t, []tarEntry{{name: "main.tf", body: strings.Repeat("# padding that does not compress well: 8f3a91c27b64e50d\n", 400) + randomText(6000)}})
		if len(big) <= 2048 {
			t.Fatalf("test archive is only %d bytes", len(big))
		}
		if rec := e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "2.0.0", big); rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("an oversize archive: status = %d, want 413 (body %s)", rec.Code, rec.Body.String())
		}

		// The same body without a Content-Length is counted as it arrives.
		body, contentType := multipartBody(t, [][2]string{{"namespace", nsAcme}, {"name", modVPC}, {"system", sysAWS}, {"version", "3.0.0"}}, []file{{"archive", "m.tar.gz", big}})
		req := httptest.NewRequest(http.MethodPost, e.moduleUploadPath(e.hosted.ID), io.NopCloser(bytes.NewReader(body)))
		req.ContentLength = -1
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Authorization", "Bearer "+tokenOwner)
		rec := httptest.NewRecorder()
		e.admin.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("an oversize archive of unknown length: status = %d, want 413", rec.Code)
		}
		if got := listVersions(t, e, e.hosted, nsAcme, modVPC, sysAWS); len(got) != 1 {
			t.Fatalf("versions = %v, want only the small one", got)
		}
	})
}

// randomText is incompressible-enough filler (a deterministic pseudo-random
// sequence), so a test archive stays larger than a small limit after gzip.
func randomText(n int) string {
	var b strings.Builder
	x := uint32(2463534242)
	for b.Len() < n {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b.WriteString(string(rune('a' + x%26)))
	}
	return b.String()
}

// Temporary files of an upload are removed on every outcome.
func TestUpload_TemporaryFilesAreRemoved(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "v")), http.StatusCreated)
		requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "1.0.0", moduleArchive(t, "v")), http.StatusConflict)
		requireStatus(t, e.uploadModule(t, e.hosted.ID, nsAcme, modVPC, sysAWS, "2.0.0", []byte("not an archive")), http.StatusBadRequest)
		requireStatus(t, e.uploadProvider(t, e.hosted.ID, nsAcme, newRelease(t, s, "random", "1.0.0", "linux_amd64"), "5.0"), http.StatusCreated)
		bad := newRelease(t, s, "random", "2.0.0", "linux_amd64")
		bad.zips[0].data = []byte("tampered")
		requireStatus(t, e.uploadProvider(t, e.hosted.ID, nsAcme, bad, "5.0"), http.StatusBadRequest)
	})
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "kurra-terraform-upload-") {
			t.Errorf("temporary file %s left behind", entry.Name())
		}
	}
}
