package terraformhosted_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/terraformhosted"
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

func newBoundedTFModuleRouter(t *testing.T, maxUpload int64) (http.Handler, *fakeTFModulePackageStore) {
	t.Helper()
	packages := newFakeTFModulePackageStore()
	deps := newTFModulePublishTestDepsWithStore(t, true, packages)
	handler := &terraformhosted.Handler{Store: packages, Gateway: deps.Gateway, Usage: &fakeUsageStore{}, Entitlement: newFakeEntitlement(true), MaxUploadBytes: maxUpload}
	deps.ExtendRoutes = func(_ *gin.Engine, admin *gin.RouterGroup, _ api.Deps) {
		handler.RegisterRoutes(admin)
	}
	return api.NewRouter(deps), packages
}

// buildTFUploadBody is newUploadRequest's body with a chosen name field,
// so a test can oversize either part.
func buildTFUploadBody(t *testing.T, name string, archive []byte) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, kv := range [][2]string{{"namespace", "acme"}, {"name", name}, {"system", "aws"}, {"version", "1.0.0"}} {
		if err := mw.WriteField(kv[0], kv[1]); err != nil {
			t.Fatalf("write field %s: %v", kv[0], err)
		}
	}
	part, err := mw.CreateFormFile("archive", "module.tar.gz")
	if err != nil {
		t.Fatalf("create archive field: %v", err)
	}
	if _, err := part.Write(archive); err != nil {
		t.Fatalf("write archive bytes: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return body.Bytes(), mw.FormDataContentType()
}

func doCountedTFUpload(router http.Handler, body []byte, contentType string, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/terraform-modules", cr)
	req.ContentLength = contentLength
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec, cr
}

func assertTFStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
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

// assertTFModuleMissing checks the store directly: a GET for an unknown
// module would fall through to the registry.terraform.io mirror.
func assertTFModuleMissing(t *testing.T, packages *fakeTFModulePackageStore) {
	t.Helper()
	if _, err := packages.GetVersion(t.Context(), "t1", "acme", "big", "aws", "1.0.0"); err == nil {
		t.Fatal("oversize module was stored")
	}
}

func TestTFModuleUpload_OversizeContentLengthRejectedBeforeReading(t *testing.T) {
	router, packages := newBoundedTFModuleRouter(t, 1024)
	body, ct := buildTFUploadBody(t, "big", make([]byte, 32<<20))

	rec, cr := doCountedTFUpload(router, body, ct, int64(len(body)))
	assertTFStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n != 0 {
		t.Fatalf("handler read %d body bytes despite an oversize Content-Length", cr.n)
	}
	assertTFModuleMissing(t, packages)
}

func TestTFModuleUpload_OversizeChunkedBodyStopsAtLimit(t *testing.T) {
	router, packages := newBoundedTFModuleRouter(t, 1024)
	body, ct := buildTFUploadBody(t, "big", make([]byte, 32<<20))

	rec, cr := doCountedTFUpload(router, body, ct, -1)
	assertTFStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n > 1<<20 {
		t.Fatalf("handler read %d body bytes, want well under 1 MiB", cr.n)
	}
	assertTFModuleMissing(t, packages)
}

func TestTFModuleUpload_OversizeFormFieldRejected(t *testing.T) {
	router, packages := newBoundedTFModuleRouter(t, 1<<20)
	body, ct := buildTFUploadBody(t, strings.Repeat("a", 4<<20), []byte("archive"))

	rec, cr := doCountedTFUpload(router, body, ct, -1)
	assertTFStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n > 2<<20 {
		t.Fatalf("handler read %d body bytes, want at most the archive limit plus the form allowance", cr.n)
	}
	assertTFModuleMissing(t, packages)
}

func TestTFModuleUpload_ArchiveJustOverLimitRejected(t *testing.T) {
	router, packages := newBoundedTFModuleRouter(t, 1024)
	body, ct := buildTFUploadBody(t, "big", make([]byte, 1025))

	rec, _ := doCountedTFUpload(router, body, ct, -1)
	assertTFStatus(t, rec, http.StatusRequestEntityTooLarge)
	assertTFModuleMissing(t, packages)
}

func TestTFModuleUpload_ArchiveAtLimitAccepted(t *testing.T) {
	router, packages := newBoundedTFModuleRouter(t, 1024)
	body, ct := buildTFUploadBody(t, "big", bytes.Repeat([]byte("a"), 1024))

	rec, _ := doCountedTFUpload(router, body, ct, int64(len(body)))
	assertTFStatus(t, rec, http.StatusCreated)
	v, err := packages.GetVersion(t.Context(), "t1", "acme", "big", "aws", "1.0.0")
	if err != nil || v.SizeBytes != 1024 {
		t.Fatalf("stored version = %+v, err = %v; want 1024 bytes", v, err)
	}
}
