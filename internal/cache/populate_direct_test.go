package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/storage/storagetest"
)

// fakeCatalogRecorder is a minimal catalog.Recorder for exercising
// Gateway.Catalog call sites (populate/PopulateFromBytes) without a real
// database — records every RecordCache call for tests to inspect.
type fakeCatalogRecorder struct {
	mu      sync.Mutex
	calls   int
	tenant  string
	key     string
	art     registry.Artifact
	size    int64
	sha256  string
	sha1    string
	sri     string
	recErr  error
	accessN int
}

func (f *fakeCatalogRecorder) RecordCache(ctx context.Context, tenantID, storageKey string, art registry.Artifact, sizeBytes int64, sha256, sha1, sri string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.tenant, f.key, f.art, f.size, f.sha256, f.sha1, f.sri = tenantID, storageKey, art, sizeBytes, sha256, sha1, sri
	return f.recErr
}

func (f *fakeCatalogRecorder) RecordAccess(ctx context.Context, storageKey string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accessN++
	return nil
}

func TestGatewayPopulateFromBytes_WritesStorageAndCatalog(t *testing.T) {
	store := memstore.New()
	gw := New(registry.NewManager(), storagetest.Shared{Store: store})
	recorder := &fakeCatalogRecorder{}
	gw.Catalog = recorder

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "helm", Name: "charts/nginx", Path: "manifests/sha256:aaaa"}
	body := []byte("manifest-json-bytes")

	if err := gw.PopulateFromBytes(context.Background(), principal, art, body); err != nil {
		t.Fatalf("PopulateFromBytes: %v", err)
	}

	rc, err := store.Get(context.Background(), storageKey(principal, art))
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != string(body) {
		t.Fatalf("stored body = %q, want %q", got, body)
	}

	if recorder.calls != 1 {
		t.Fatalf("expected 1 RecordCache call, got %d", recorder.calls)
	}
	if recorder.tenant != "t1" || recorder.art != art || recorder.size != int64(len(body)) {
		t.Fatalf("unexpected RecordCache args: tenant=%q art=%+v size=%d", recorder.tenant, recorder.art, recorder.size)
	}
	wantSHA256 := sha256.Sum256(body)
	if recorder.sha256 != hex.EncodeToString(wantSHA256[:]) {
		t.Fatalf("sha256 = %q, want %q", recorder.sha256, hex.EncodeToString(wantSHA256[:]))
	}
}

// Regression test: this is exactly the gap that left tag-resolved
// docker/helm manifests with no catalog row at all — see
// internal/api.ociProxyGetAuthenticated's doc.
func TestGatewayPopulateFromBytes_IdempotentWhenAlreadyPopulated(t *testing.T) {
	store := memstore.New()
	gw := New(registry.NewManager(), storagetest.Shared{Store: store})
	recorder := &fakeCatalogRecorder{}
	gw.Catalog = recorder

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/nginx", Path: "manifests/sha256:aaaa"}

	if err := gw.PopulateFromBytes(context.Background(), principal, art, []byte("first")); err != nil {
		t.Fatalf("first PopulateFromBytes: %v", err)
	}
	// A second call for the same key (e.g. a second tag pointing at the
	// same digest, or a race with a concurrent digest-addressed fetch)
	// must not re-write storage or double-record the catalog.
	if err := gw.PopulateFromBytes(context.Background(), principal, art, []byte("second")); err != nil {
		t.Fatalf("second PopulateFromBytes: %v", err)
	}

	if recorder.calls != 1 {
		t.Fatalf("expected exactly 1 RecordCache call across both, got %d", recorder.calls)
	}
	rc, err := store.Get(context.Background(), storageKey(principal, art))
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "first" {
		t.Fatalf("stored body = %q, want the original %q (second call must be a no-op)", got, "first")
	}
}

// PutFromBytes is for a caller holding a DB claim: an existing blob is an
// orphan and must be replaced, with the catalog re-recorded for the new bytes.
func TestGatewayPutFromBytes_ExplicitStorageKeyHasNoTenantPrefix(t *testing.T) {
	store := memstore.New()
	gw := New(registry.NewManager(), storagetest.Shared{Store: store})

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm-published", Name: "left-pad", Path: "left-pad-1.0.0.tgz", StorageKey: "reg-1/npm/left-pad/left-pad-1.0.0.tgz"}
	if err := gw.PutFromBytes(context.Background(), principal, art, []byte("body")); err != nil {
		t.Fatalf("PutFromBytes: %v", err)
	}
	if ok, err := store.Exists(context.Background(), "reg-1/npm/left-pad/left-pad-1.0.0.tgz"); err != nil || !ok {
		t.Fatalf("object not at the explicit key: exists=%v err=%v", ok, err)
	}
	if ok, _ := store.Exists(context.Background(), "t1/npm-published/left-pad/left-pad-1.0.0.tgz"); ok {
		t.Fatal("object also written under the tenant-prefixed key")
	}
	rc, err := gw.GetDirect(context.Background(), principal, art)
	if err != nil {
		t.Fatalf("GetDirect: %v", err)
	}
	_ = rc.Close()
}

func TestGatewayPutFromBytes_OverwritesExistingKey(t *testing.T) {
	store := memstore.New()
	gw := New(registry.NewManager(), storagetest.Shared{Store: store})
	recorder := &fakeCatalogRecorder{}
	gw.Catalog = recorder

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "npm-published", Name: "left-pad", Path: "left-pad-1.0.0.tgz"}

	if err := gw.PopulateFromBytes(context.Background(), principal, art, []byte("orphan")); err != nil {
		t.Fatalf("PopulateFromBytes: %v", err)
	}
	if err := gw.PutFromBytes(context.Background(), principal, art, []byte("claimed")); err != nil {
		t.Fatalf("PutFromBytes: %v", err)
	}

	rc, err := store.Get(context.Background(), storageKey(principal, art))
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "claimed" {
		t.Fatalf("stored body = %q, want %q", got, "claimed")
	}
	want := sha256.Sum256([]byte("claimed"))
	if recorder.calls != 2 || recorder.sha256 != hex.EncodeToString(want[:]) {
		t.Fatalf("RecordCache calls = %d, sha256 = %q, want 2 calls ending with the new bytes' digest", recorder.calls, recorder.sha256)
	}
}

func TestGatewayPopulateFromBytes_NilCatalogStillWritesStorage(t *testing.T) {
	store := memstore.New()
	gw := New(registry.NewManager(), storagetest.Shared{Store: store}) // Catalog left nil — OSS default

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "helm", Name: "charts/nginx", Path: "manifests/sha256:bbbb"}

	if err := gw.PopulateFromBytes(context.Background(), principal, art, []byte("chart-manifest")); err != nil {
		t.Fatalf("PopulateFromBytes: %v", err)
	}
	rc, err := store.Get(context.Background(), storageKey(principal, art))
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	rc.Close()
}

// A Catalog.RecordCache failure must never surface as a PopulateFromBytes
// error — same graceful-degradation posture as populate's own
// RecordCache call (recordBestEffortError, not a returned error): the
// body is already relayed to the client by the time the caller
// (ociProxyGetAuthenticated) even reaches this, so failing here would
// have nothing left to undo, only a bookkeeping gap to note.
func TestGatewayPopulateFromBytes_CatalogErrorDoesNotFailThePopulate(t *testing.T) {
	store := memstore.New()
	gw := New(registry.NewManager(), storagetest.Shared{Store: store})
	recorder := &fakeCatalogRecorder{recErr: errors.New("db unavailable")}
	gw.Catalog = recorder

	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "docker", Name: "library/nginx", Path: "manifests/sha256:cccc"}

	if err := gw.PopulateFromBytes(context.Background(), principal, art, []byte("manifest")); err != nil {
		t.Fatalf("PopulateFromBytes: %v, want nil despite Catalog.RecordCache failing", err)
	}
	if recorder.calls != 1 {
		t.Fatalf("expected RecordCache to still have been attempted once, got %d", recorder.calls)
	}
	rc, err := store.Get(context.Background(), storageKey(principal, art))
	if err != nil {
		t.Fatalf("store.Get: %v, want the storage write to have succeeded regardless", err)
	}
	rc.Close()
}

// failingReader fails after its first read, like a connection dropping
// mid-upload.
type failingReader struct{ read bool }

func (f *failingReader) Read(p []byte) (int, error) {
	if f.read {
		return 0, errors.New("connection reset")
	}
	f.read = true
	return copy(p, "partial"), nil
}

// PutBlob leaves an object that is already at a content-addressed key alone,
// records the catalog row each time, and never deletes the key when a write
// fails, since another upload of the same content may rely on it.
func TestGatewayPutBlob_KeepsExistingObjectAndNeverDeletesOnFailure(t *testing.T) {
	store := memstore.New()
	gw := New(registry.NewManager(), storagetest.Shared{Store: store})
	recorder := &fakeCatalogRecorder{}
	gw.Catalog = recorder
	principal := auth.Principal{TenantID: "t1"}
	art := registry.Artifact{Ecosystem: "pypi-published", Name: "demo", Path: "demo-1.0.tar.gz", StorageKey: "reg-1/pypi/blobs/sha256/aa"}
	ctx := context.Background()

	if err := gw.PutBlob(ctx, principal, art, strings.NewReader("content"), BlobInfo{Size: 7, SHA256: "aa"}); err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	// The object exists, so a failing reader is never read.
	if err := gw.PutBlob(ctx, principal, art, &failingReader{}, BlobInfo{Size: 7, SHA256: "aa"}); err != nil {
		t.Fatalf("PutBlob over an existing object: %v", err)
	}
	if recorder.calls != 2 || recorder.size != 7 || recorder.sha256 != "aa" {
		t.Fatalf("RecordCache calls = %d size = %d sha256 = %q, want 2 calls with the given info", recorder.calls, recorder.size, recorder.sha256)
	}

	other := registry.Artifact{Ecosystem: "pypi-published", Name: "demo", Path: "x", StorageKey: "reg-1/pypi/blobs/sha256/bb"}
	if err := gw.PutBlob(ctx, principal, other, &failingReader{}, BlobInfo{}); err == nil {
		t.Fatal("PutBlob with a failing reader returned nil")
	}
	rc, err := store.Get(ctx, art.StorageKey)
	if err != nil {
		t.Fatalf("existing object gone after another write failed: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "content" {
		t.Fatalf("stored body = %q, want %q", got, "content")
	}
}
