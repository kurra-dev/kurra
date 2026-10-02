package gomodhosted_test

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/json"
	"hash/crc32"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/gomodhosted"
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

func newBoundedGoModRouter(t *testing.T, maxUpload int64) (http.Handler, *fakeGoModPackageStore) {
	t.Helper()
	packages := newFakeGoModPackageStore()
	deps := newGoModulePublishTestDepsWithStore(t, true, packages)
	ent := newFakeEntitlement(true)
	deps.ExtendRoutes = func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
		(&gomodhosted.Handler{Store: packages, Gateway: d.Gateway, Entitlement: ent, MaxUploadBytes: maxUpload}).RegisterRoutes(admin)
	}
	return api.NewRouter(deps), packages
}

// buildModuleUploadBody is newUploadRequest's body with a chosen module
// field, so a test can oversize either part.
func buildModuleUploadBody(t *testing.T, modulePath string, zipBytes []byte) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("module", modulePath); err != nil {
		t.Fatalf("write module field: %v", err)
	}
	if err := mw.WriteField("version", "v1.0.0"); err != nil {
		t.Fatalf("write version field: %v", err)
	}
	part, err := mw.CreateFormFile("zip", "module.zip")
	if err != nil {
		t.Fatalf("create zip field: %v", err)
	}
	if _, err := part.Write(zipBytes); err != nil {
		t.Fatalf("write zip bytes: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return body.Bytes(), mw.FormDataContentType()
}

func doCountedModuleUpload(router http.Handler, body []byte, contentType string, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/go-modules", cr)
	req.ContentLength = contentLength
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec, cr
}

func assertGoModStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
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

// assertGoModMissing checks the store directly: a GET for an unknown
// module would fall through to the proxy.golang.org mirror.
func assertGoModMissing(t *testing.T, packages *fakeGoModPackageStore) {
	t.Helper()
	if _, err := packages.GetVersion(t.Context(), "t1", boundedModule, "v1.0.0"); err == nil {
		t.Fatal("oversize module was stored")
	}
}

func TestGoModuleUpload_OversizeContentLengthRejectedBeforeReading(t *testing.T) {
	router, packages := newBoundedGoModRouter(t, 1024)
	body, ct := buildModuleUploadBody(t, boundedModule, make([]byte, 32<<20))

	rec, cr := doCountedModuleUpload(router, body, ct, int64(len(body)))
	assertGoModStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n != 0 {
		t.Fatalf("handler read %d body bytes despite an oversize Content-Length", cr.n)
	}
	assertGoModMissing(t, packages)
}

func TestGoModuleUpload_OversizeChunkedBodyStopsAtLimit(t *testing.T) {
	router, packages := newBoundedGoModRouter(t, 1024)
	body, ct := buildModuleUploadBody(t, boundedModule, make([]byte, 32<<20))

	rec, cr := doCountedModuleUpload(router, body, ct, -1)
	assertGoModStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n > 1<<20 {
		t.Fatalf("handler read %d body bytes, want well under 1 MiB", cr.n)
	}
	assertGoModMissing(t, packages)
}

func TestGoModuleUpload_OversizeFormFieldRejected(t *testing.T) {
	router, packages := newBoundedGoModRouter(t, 1<<20)
	body, ct := buildModuleUploadBody(t, strings.Repeat("a", 4<<20), buildModuleZip(t, boundedModule, "v1.0.0"))

	rec, cr := doCountedModuleUpload(router, body, ct, -1)
	assertGoModStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n > 2<<20 {
		t.Fatalf("handler read %d body bytes, want at most the zip limit plus the form allowance", cr.n)
	}
	assertGoModMissing(t, packages)
}

func TestGoModuleUpload_ZipJustOverLimitRejected(t *testing.T) {
	zipBytes := buildModuleZip(t, boundedModule, "v1.0.0")
	router, packages := newBoundedGoModRouter(t, int64(len(zipBytes)-1))
	body, ct := buildModuleUploadBody(t, boundedModule, zipBytes)

	rec, _ := doCountedModuleUpload(router, body, ct, -1)
	assertGoModStatus(t, rec, http.StatusRequestEntityTooLarge)
	assertGoModMissing(t, packages)
}

func TestGoModuleUpload_ZipAtLimitAccepted(t *testing.T) {
	zipBytes := buildModuleZip(t, boundedModule, "v1.0.0")
	router, packages := newBoundedGoModRouter(t, int64(len(zipBytes)))
	body, ct := buildModuleUploadBody(t, boundedModule, zipBytes)

	rec, _ := doCountedModuleUpload(router, body, ct, int64(len(body)))
	assertGoModStatus(t, rec, http.StatusCreated)
	v, err := packages.GetVersion(t.Context(), "t1", boundedModule, "v1.0.0")
	if err != nil || v.SizeBytes != int64(len(zipBytes)) {
		t.Fatalf("stored version = %+v, err = %v; want %d bytes", v, err, len(zipBytes))
	}
}

// A go.mod whose header declares a few bytes but whose data inflates to
// 64 MiB is refused without inflating it. Guard test: archive/zip already
// stops at the declared size, so this passed before the size limits were added too.
func TestGoModuleUpload_GoModInflationBombRejected(t *testing.T) {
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

	router, packages := newBoundedGoModRouter(t, 1<<20)
	body, ct := buildModuleUploadBody(t, boundedModule, buf.Bytes())

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	rec, _ := doCountedModuleUpload(router, body, ct, int64(len(body)))
	runtime.ReadMemStats(&after)

	assertGoModStatus(t, rec, http.StatusBadRequest)
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 16<<20 {
		t.Fatalf("handler allocated %d bytes for a %d-byte zip", alloc, buf.Len())
	}
	assertGoModMissing(t, packages)
}
