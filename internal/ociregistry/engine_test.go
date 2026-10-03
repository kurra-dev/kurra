package ociregistry_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/ociregistry/memory"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

type fixture struct {
	meta  *memory.Store
	store *memstore.Store
	scope ociregistry.Scope
	now   time.Time
}

func newFixture() *fixture {
	return &fixture{
		meta: memory.New(), store: memstore.New(), now: time.Now().UTC(),
		scope: ociregistry.Scope{TenantID: uuid.NewString(), RegistryID: uuid.NewString()},
	}
}

// engine builds an engine over the fixture's stores, as a replica would per request.
func (f *fixture) engine(t *testing.T, mutate ...func(*ociregistry.Config)) *ociregistry.Engine {
	t.Helper()
	cfg := ociregistry.Config{
		TenantID: f.scope.TenantID, RegistryID: f.scope.RegistryID, Meta: f.meta, Blobs: ociregistry.NewBlobStore(f.store),
		Now: func() time.Time { return f.now },
	}
	for _, m := range mutate {
		m(&cfg)
	}
	e, err := ociregistry.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func digestOf(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

func wantError(t *testing.T, err error, status int, code string) {
	t.Helper()
	e, ok := ociregistry.AsError(err)
	if !ok || e.Status != status || e.Code != code {
		t.Fatalf("error %v, want %d %s", err, status, code)
	}
}

func TestNewValidatesConfig(t *testing.T) {
	f := newFixture()
	blobs := ociregistry.NewBlobStore(f.store)
	for name, cfg := range map[string]ociregistry.Config{
		"no tenant":   {RegistryID: "r", Meta: f.meta, Blobs: blobs},
		"no registry": {TenantID: "t", Meta: f.meta, Blobs: blobs},
		"no meta":     {TenantID: "t", RegistryID: "r", Blobs: blobs},
		"no blobs":    {TenantID: "t", RegistryID: "r", Meta: f.meta},
	} {
		if _, err := ociregistry.New(cfg); err == nil {
			t.Errorf("%s: New succeeded", name)
		}
	}
}

// Each chunk can be handled by a different engine, as on different replicas:
// the digest state travels through the metadata store.
func TestChunksResumeAcrossEngines(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	data := bytes.Repeat([]byte("resume me "), 5000)

	u, err := f.engine(t).StartUpload(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	for off := 0; off < len(data); off += 7000 {
		end := min(off+7000, len(data))
		got, err := f.engine(t).AppendUpload(ctx, "app", u.ID, bytes.NewReader(data[off:end]), int64(off))
		if err != nil {
			t.Fatal(err)
		}
		if got.Offset != int64(end) {
			t.Fatalf("offset %d, want %d", got.Offset, end)
		}
	}
	b, err := f.engine(t).FinishUpload(ctx, "app", u.ID, digestOf(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.Size != int64(len(data)) {
		t.Fatalf("size %d, want %d", b.Size, len(data))
	}
	rc, err := f.engine(t).OpenBlob(ctx, b, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if got, _ := io.ReadAll(rc); !bytes.Equal(got, data) {
		t.Fatal("assembled blob differs from the data pushed")
	}
	if f.store.Len() != 1 {
		t.Fatalf("%d objects left, want the blob only", f.store.Len())
	}
	refs, err := f.engine(t).BlobRefs(ctx, b.Digest)
	if err != nil || refs.Repos != 1 || refs.Manifests != 0 {
		t.Fatalf("BlobRefs = %+v, %v", refs, err)
	}
}

func TestBlobSizeBounds(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	e := f.engine(t, func(c *ociregistry.Config) { c.MaxBlobBytes = 10 })

	big := bytes.Repeat([]byte("x"), 11)
	_, err := e.PutBlob(ctx, "app", digestOf(big), bytes.NewReader(big))
	wantError(t, err, http.StatusRequestEntityTooLarge, "SIZE_INVALID")
	if f.store.Len() != 0 {
		t.Fatalf("an oversize monolithic upload left %d objects", f.store.Len())
	}
	exact := bytes.Repeat([]byte("x"), 10)
	if _, err := e.PutBlob(ctx, "app", digestOf(exact), bytes.NewReader(exact)); err != nil {
		t.Fatalf("a blob at the limit: %v", err)
	}

	// The bound applies to the running total of a chunked upload.
	u, err := e.StartUpload(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.AppendUpload(ctx, "app", u.ID, strings.NewReader("123456"), -1); err != nil {
		t.Fatal(err)
	}
	_, err = e.AppendUpload(ctx, "app", u.ID, strings.NewReader("78901"), -1)
	wantError(t, err, http.StatusRequestEntityTooLarge, "SIZE_INVALID")
	st, err := e.UploadStatus(ctx, "app", u.ID)
	if err != nil || st.Offset != 6 {
		t.Fatalf("after a refused chunk: %+v, %v; want the upload at 6 bytes", st, err)
	}
	// The failed chunk can be retried smaller, and no lease is left behind.
	if _, err := e.AppendUpload(ctx, "app", u.ID, strings.NewReader("7890"), 6); err != nil {
		t.Fatalf("retry after a refused chunk: %v", err)
	}
}

func TestManifestSizeBound(t *testing.T) {
	f := newFixture()
	e := f.engine(t, func(c *ociregistry.Config) { c.MaxManifestBytes = 64 })
	_, err := e.PutManifest(context.Background(), "app", "v1", ociregistry.MediaTypeOCIManifest, bytes.Repeat([]byte(" "), 65))
	wantError(t, err, http.StatusRequestEntityTooLarge, "SIZE_INVALID")
	if e.MaxManifestBytes() != 64 {
		t.Fatalf("MaxManifestBytes = %d", e.MaxManifestBytes())
	}
}

func TestUploadExpiryAndReaper(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	e := f.engine(t, func(c *ociregistry.Config) { c.UploadTTL = time.Hour })

	idle, err := e.StartUpload(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	active, err := e.StartUpload(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{idle.ID, active.ID} {
		if _, err := e.AppendUpload(ctx, "app", id, strings.NewReader("part"), -1); err != nil {
			t.Fatal(err)
		}
	}
	if f.store.Len() != 2 {
		t.Fatalf("%d chunk objects, want 2", f.store.Len())
	}

	// Activity pushes the expiry out; the idle session lapses.
	f.now = f.now.Add(40 * time.Minute)
	if _, err := e.AppendUpload(ctx, "app", active.ID, strings.NewReader("more"), -1); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(40 * time.Minute)
	_, err = e.UploadStatus(ctx, "app", idle.ID)
	wantError(t, err, http.StatusNotFound, "BLOB_UPLOAD_UNKNOWN")
	_, err = e.AppendUpload(ctx, "app", idle.ID, strings.NewReader("late"), -1)
	wantError(t, err, http.StatusNotFound, "BLOB_UPLOAD_UNKNOWN")
	if _, err := e.UploadStatus(ctx, "app", active.ID); err != nil {
		t.Fatalf("active session: %v", err)
	}

	n, err := e.ReapUploads(ctx)
	if err != nil || n != 1 {
		t.Fatalf("ReapUploads = %d, %v; want 1", n, err)
	}
	if f.store.Len() != 2 { // the active session's two chunks
		t.Fatalf("%d objects after the reap, want the active session's 2", f.store.Len())
	}
	if n, _ := e.ReapUploads(ctx); n != 0 {
		t.Fatalf("second reap removed %d", n)
	}
}

func TestEmptyConfigBlobCreatedOnDemand(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	e := f.engine(t)
	body := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"mediaType":"application/vnd.oci.empty.v1+json","digest":"sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a","size":2},"layers":[]}`
	if _, err := e.PutManifest(ctx, "app", "v1", "", []byte(body)); err != nil {
		t.Fatal(err)
	}
	b, err := e.StatBlob(ctx, "app", "sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a")
	if err != nil || b.Size != 2 {
		t.Fatalf("empty blob: %+v, %v", b, err)
	}
	rc, _ := e.OpenBlob(ctx, b, 0, -1)
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != "{}" {
		t.Fatalf("empty blob content %q", got)
	}
}

func TestPutManifestRecordsBlobReferences(t *testing.T) {
	f := newFixture()
	ctx := context.Background()
	e := f.engine(t)
	layer := []byte("layer")
	cfg := []byte("{}")
	for _, d := range [][]byte{layer, cfg} {
		if _, err := e.PutBlob(ctx, "a", digestOf(d), bytes.NewReader(d)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.PutBlob(ctx, "b", digestOf(layer), bytes.NewReader(layer)); err != nil {
		t.Fatal(err)
	}
	body := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"` + digestOf(cfg) + `","size":2},"layers":[{"mediaType":"application/vnd.oci.image.layer.v1.tar","digest":"` + digestOf(layer) + `","size":5},{"mediaType":"application/vnd.oci.image.layer.v1.tar","digest":"` + digestOf(layer) + `","size":5}]}`
	if _, err := e.PutManifest(ctx, "a", "v1", "", []byte(body)); err != nil {
		t.Fatal(err)
	}
	refs, err := e.BlobRefs(ctx, digestOf(layer))
	if err != nil || refs.Repos != 2 || refs.Manifests != 1 {
		t.Fatalf("layer refs = %+v, %v; want 2 repos and 1 manifest (a repeated layer counts once)", refs, err)
	}
	_, err = e.BlobRefs(ctx, "nope")
	wantError(t, err, http.StatusBadRequest, "DIGEST_INVALID")
}

func TestStoreErrorsAreNotRegistryErrors(t *testing.T) {
	if _, ok := ociregistry.AsError(errors.New("boom")); ok {
		t.Fatal("a plain error was taken for a registry error")
	}
}

func TestBlobStoreRange(t *testing.T) {
	store := memstore.New()
	bs := ociregistry.NewBlobStore(store)
	ctx := context.Background()
	if _, err := bs.Put(ctx, "k", strings.NewReader("0123456789")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		off, n int64
		want   string
	}{{0, -1, "0123456789"}, {3, 4, "3456"}, {8, -1, "89"}, {9, 100, "9"}, {0, 0, ""}} {
		rc, err := bs.Get(ctx, "k", c.off, c.n)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(rc)
		rc.Close()
		if string(got) != c.want {
			t.Errorf("Get(%d, %d) = %q, want %q", c.off, c.n, got, c.want)
		}
	}
}

func TestGrammar(t *testing.T) {
	for _, n := range []string{"a", "a/b", "a.b/c_d/e-f", "a__b", "a---b", "0/1", strings.Repeat("a", 255)} {
		if !ociregistry.ValidName(n) {
			t.Errorf("name %q rejected", n)
		}
	}
	for _, n := range []string{"", "A", "a/", "/a", "a//b", "-a", "a-", "a._b", "a..b", "a b", "a:b", "a@b", strings.Repeat("a", 256)} {
		if ociregistry.ValidName(n) {
			t.Errorf("name %q accepted", n)
		}
	}
	for _, tag := range []string{"latest", "v1.2.3", "_x", "A-b_c.d", strings.Repeat("a", 128)} {
		if !ociregistry.ValidTag(tag) {
			t.Errorf("tag %q rejected", tag)
		}
	}
	for _, tag := range []string{"", ".x", "-x", "a b", "a:b", strings.Repeat("a", 129)} {
		if ociregistry.ValidTag(tag) {
			t.Errorf("tag %q accepted", tag)
		}
	}
	d := "sha256:" + strings.Repeat("a", 64)
	if !ociregistry.ValidDigest(d) || !ociregistry.ValidDigestSyntax(d) {
		t.Error("sha256 digest rejected")
	}
	for _, bad := range []string{"sha256:" + strings.Repeat("A", 64), "sha256:" + strings.Repeat("a", 63), "sha512:" + strings.Repeat("a", 128), "", "latest"} {
		if ociregistry.ValidDigest(bad) {
			t.Errorf("digest %q accepted", bad)
		}
	}
	if !ociregistry.ValidDigestSyntax("sha512:" + strings.Repeat("a", 128)) {
		t.Error("sha512 syntax rejected")
	}
}
