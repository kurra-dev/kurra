package pypihosted_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/pypihosted"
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

func newBoundedPyPIRouter(t *testing.T, maxUpload int64) (http.Handler, *pypihosted.Handler) {
	t.Helper()
	deps := newPyPIPublishTestDeps(t, true)
	ext := deps.PyPIHosted.(*pypihosted.Handler)
	ext.MaxUploadBytes = maxUpload
	return api.NewRouter(deps), ext
}

func doCountedUpload(router http.Handler, body []byte, contentType string, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPost, "/pypi/legacy/", cr)
	req.ContentLength = contentLength
	req.Header.Set("Content-Type", contentType)
	req.SetBasicAuth("__token__", "cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec, cr
}

// assertPyPIUploadMissing checks the store directly: a GET for an unknown
// project would fall through to the pypi.org mirror.
func assertPyPIUploadMissing(t *testing.T, ext *pypihosted.Handler) {
	t.Helper()
	if _, err := ext.Store.GetPackage(t.Context(), "t1", "big"); err == nil {
		t.Fatal("oversize upload was stored")
	}
}

func TestPyPIUpload_OversizeContentLengthRejectedBeforeReading(t *testing.T) {
	router, ext := newBoundedPyPIRouter(t, 1024)
	body, ct := buildUploadBody(t, "big", "1.0.0", strings.Repeat("x", 32<<20))

	rec, cr := doCountedUpload(router, body.Bytes(), ct, int64(body.Len()))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	if cr.n != 0 {
		t.Fatalf("handler read %d body bytes despite an oversize Content-Length", cr.n)
	}
	assertPyPIUploadMissing(t, ext)
}

func TestPyPIUpload_OversizeFileStopsAtLimit(t *testing.T) {
	router, ext := newBoundedPyPIRouter(t, 1024)
	body, ct := buildUploadBody(t, "big", "1.0.0", strings.Repeat("x", 32<<20))

	rec, cr := doCountedUpload(router, body.Bytes(), ct, -1)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	// Reading stops just past the 1 KiB file limit (plus read-ahead), not at the 32 MiB body.
	if cr.n > 1<<20 {
		t.Fatalf("handler read %d body bytes, want well under 1 MiB", cr.n)
	}
	assertPyPIUploadMissing(t, ext)
}

func TestPyPIUpload_FileJustOverLimitRejected(t *testing.T) {
	router, ext := newBoundedPyPIRouter(t, 1024)
	body, ct := buildUploadBody(t, "big", "1.0.0", strings.Repeat("x", 1025))

	rec, _ := doCountedUpload(router, body.Bytes(), ct, int64(body.Len()))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	assertPyPIUploadMissing(t, ext)
}

func TestPyPIUpload_OversizeFormFieldsRejected(t *testing.T) {
	router, ext := newBoundedPyPIRouter(t, 1024)
	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	for k, v := range map[string]string{"name": "big", "version": "1.0.0", "description": strings.Repeat("d", 17<<20)} {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	part, _ := mw.CreateFormFile("content", "big-1.0.0.tar.gz")
	_, _ = part.Write([]byte("sdist"))
	_ = mw.Close()

	rec, _ := doCountedUpload(router, body.Bytes(), mw.FormDataContentType(), -1)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	assertPyPIUploadMissing(t, ext)
}

func TestPyPIUpload_FileAtLimitAccepted(t *testing.T) {
	router, _ := newBoundedPyPIRouter(t, 1024)
	content := strings.Repeat("x", 1024)
	body, ct := buildUploadBody(t, "fits", "1.0.0", content)

	rec, _ := doCountedUpload(router, body.Bytes(), ct, int64(body.Len()))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	rec = doPyPIRequest(router, http.MethodGet, "/pypi/files/fits/fits-1.0.0.tar.gz", "cg_test")
	if rec.Body.String() != content {
		t.Fatalf("stored file is %d bytes, want 1024", rec.Body.Len())
	}
}
