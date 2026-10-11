package gomodhosted_test

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/json"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
)

// countingReader records how many body bytes the handler actually pulled.
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

const boundedModule = "example.com/acme/big"

// newBoundedEnv is an env whose upload limit is maxUpload.
func newBoundedEnv(t *testing.T, maxUpload int64) *env {
	t.Helper()
	e := newEnv(t)
	e.handler.MaxUploadBytes = maxUpload
	return e
}

func (e *env) doCountedUpload(body []byte, contentType string, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPost, e.uploadPath(e.hosted), cr)
	req.ContentLength = contentLength
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer kurra_test")
	rec := httptest.NewRecorder()
	e.router().ServeHTTP(rec, req)
	return rec, cr
}

func assertEnvelopeStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
	if want < 400 {
		return
	}
	var env api.ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code == "" {
		t.Fatalf("error body = %q, want the /api/v1 error envelope", rec.Body.String())
	}
}

// assertNothingStored checks the store directly: nothing of an oversize
// upload was kept.
func assertNothingStored(t *testing.T, e *env) {
	t.Helper()
	if _, err := e.packages.GetVersion(t.Context(), e.tenant, e.hosted, boundedModule, "v1.0.0"); err == nil {
		t.Fatal("oversize module was stored")
	}
	if e.blobs.Len() != 0 {
		t.Fatalf("%d objects stored by a refused upload", e.blobs.Len())
	}
}

func TestUpload_OversizeContentLengthRejectedBeforeReading(t *testing.T) {
	e := newBoundedEnv(t, 1024)
	body, ct := uploadBody(t, boundedModule, "v1.0.0", make([]byte, 32<<20))

	rec, cr := e.doCountedUpload(body, ct, int64(len(body)))
	assertEnvelopeStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n != 0 {
		t.Fatalf("handler read %d body bytes despite an oversize Content-Length", cr.n)
	}
	assertNothingStored(t, e)
}

func TestUpload_OversizeChunkedBodyStopsAtLimit(t *testing.T) {
	e := newBoundedEnv(t, 1024)
	body, ct := uploadBody(t, boundedModule, "v1.0.0", make([]byte, 32<<20))

	rec, cr := e.doCountedUpload(body, ct, -1)
	assertEnvelopeStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n > 1<<20 {
		t.Fatalf("handler read %d body bytes, want well under 1 MiB", cr.n)
	}
	assertNothingStored(t, e)
}

func TestUpload_OversizeFormFieldRejected(t *testing.T) {
	e := newBoundedEnv(t, 1<<20)
	body, ct := uploadBody(t, strings.Repeat("a", 4<<20), "v1.0.0", buildModuleZip(t, boundedModule, "v1.0.0"))

	rec, cr := e.doCountedUpload(body, ct, -1)
	assertEnvelopeStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n > 2<<20 {
		t.Fatalf("handler read %d body bytes, want at most the zip limit plus the form allowance", cr.n)
	}
	assertNothingStored(t, e)
}

func TestUpload_ZipJustOverLimitRejected(t *testing.T) {
	zipBytes := buildModuleZip(t, boundedModule, "v1.0.0")
	e := newBoundedEnv(t, int64(len(zipBytes)-1))
	body, ct := uploadBody(t, boundedModule, "v1.0.0", zipBytes)

	rec, _ := e.doCountedUpload(body, ct, -1)
	assertEnvelopeStatus(t, rec, http.StatusRequestEntityTooLarge)
	assertNothingStored(t, e)
}

func TestUpload_ZipAtLimitAccepted(t *testing.T) {
	zipBytes := buildModuleZip(t, boundedModule, "v1.0.0")
	e := newBoundedEnv(t, int64(len(zipBytes)))
	body, ct := uploadBody(t, boundedModule, "v1.0.0", zipBytes)

	rec, _ := e.doCountedUpload(body, ct, int64(len(body)))
	assertEnvelopeStatus(t, rec, http.StatusCreated)
	v, err := e.packages.GetVersion(t.Context(), e.tenant, e.hosted, boundedModule, "v1.0.0")
	if err != nil || v.SizeBytes != int64(len(zipBytes)) {
		t.Fatalf("stored version = %+v, err = %v; want %d bytes", v, err, len(zipBytes))
	}
}

// The zip is streamed to a temporary file, never held whole in memory, and
// the file is removed on every outcome.
func TestUpload_TemporaryFilesRemovedOnEveryOutcome(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	e := newEnv(t)
	router := e.router()

	e.mustUpload(t, router, boundedModule, "v1.0.0", buildModuleZip(t, boundedModule, "v1.0.0"))                                              // 201
	requireStatus(t, e.upload(t, router, e.hosted, boundedModule, "v1.0.0", buildModuleZip(t, boundedModule, "v1.0.0")), http.StatusConflict) // 409
	requireStatus(t, e.upload(t, router, e.hosted, boundedModule, "v1.0.1", []byte("not a zip")), http.StatusBadRequest)                      // 400
	requireStatus(t, e.upload(t, router, e.hosted, boundedModule, "bad", buildModuleZip(t, boundedModule, "v1.0.0")), http.StatusBadRequest)  // 400 before the zip

	left, err := filepath.Glob(filepath.Join(tmp, "kurra-gomod-upload-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		entries, _ := os.ReadDir(tmp)
		t.Fatalf("temporary files left behind: %v (dir: %v)", left, entries)
	}
}

// A go.mod whose header declares a few bytes but whose data inflates to
// 64 MiB is refused without inflating it. Guard test: archive/zip already
// stops at the declared size.
func TestUpload_GoModInflationBombRejected(t *testing.T) {
	var deflated bytes.Buffer
	fw, err := flate.NewWriter(&deflated, flate.BestCompression)
	if err != nil {
		t.Fatalf("flate writer: %v", err)
	}
	inflated := append([]byte("module "+boundedModule+"\n"), bytes.Repeat([]byte("\n"), 64<<20)...)
	if _, err := fw.Write(inflated); err != nil {
		t.Fatalf("deflate: %v", err)
	}
	if err := fw.Close(); err != nil {
		t.Fatalf("close flate: %v", err)
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateRaw(&zip.FileHeader{
		Name:               boundedModule + "@v1.0.0/go.mod",
		Method:             zip.Deflate,
		CRC32:              crc32.ChecksumIEEE(inflated[:32]),
		CompressedSize64:   uint64(deflated.Len()),
		UncompressedSize64: 32,
	})
	if err != nil {
		t.Fatalf("create raw entry: %v", err)
	}
	if _, err := w.Write(deflated.Bytes()); err != nil {
		t.Fatalf("write raw entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	e := newBoundedEnv(t, 1<<20)
	body, ct := uploadBody(t, boundedModule, "v1.0.0", buf.Bytes())

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	rec, _ := e.doCountedUpload(body, ct, int64(len(body)))
	runtime.ReadMemStats(&after)

	assertEnvelopeStatus(t, rec, http.StatusBadRequest)
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 16<<20 {
		t.Fatalf("handler allocated %d bytes for a %d-byte zip", alloc, buf.Len())
	}
	assertNothingStored(t, e)
}
