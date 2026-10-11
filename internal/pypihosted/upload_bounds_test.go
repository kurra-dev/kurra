package pypihosted_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

func newBoundedEnv(t *testing.T, maxUpload int64) *env {
	t.Helper()
	e := newEnv(t)
	e.handler.MaxUploadBytes = maxUpload
	return e
}

func doCountedUpload(router http.Handler, body []byte, contentType string, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPost, "/pypi/main/legacy/", cr)
	req.ContentLength = contentLength
	req.Header.Set("Content-Type", contentType)
	req.SetBasicAuth("__token__", "kurra_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec, cr
}

// assertNothingStored checks the store and the bucket directly.
func assertNothingStored(t *testing.T, e *env, name string) {
	t.Helper()
	if _, err := e.packages.GetPackage(t.Context(), "t1", hostedID, name); err == nil {
		t.Fatal("oversize upload was stored")
	}
	if e.blobs.Len() != 0 {
		t.Fatalf("oversize upload left %d objects in storage", e.blobs.Len())
	}
}

func TestUpload_OversizeContentLengthRejectedBeforeReading(t *testing.T) {
	e := newBoundedEnv(t, 1024)
	body, ct := uploadSpec{name: "big", content: []byte(strings.Repeat("x", 32<<20))}.body(t)

	rec, cr := doCountedUpload(e.router(), body.Bytes(), ct, int64(body.Len()))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	if cr.n != 0 {
		t.Fatalf("handler read %d body bytes despite an oversize Content-Length", cr.n)
	}
	assertNothingStored(t, e, "big")
}

func TestUpload_OversizeFileStopsAtLimit(t *testing.T) {
	e := newBoundedEnv(t, 1024)
	body, ct := uploadSpec{name: "big", content: []byte(strings.Repeat("x", 32<<20))}.body(t)

	rec, cr := doCountedUpload(e.router(), body.Bytes(), ct, -1)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	// Reading stops just past the 1 KiB file limit (plus read-ahead), not at the 32 MiB body.
	if cr.n > 1<<20 {
		t.Fatalf("handler read %d body bytes, want well under 1 MiB", cr.n)
	}
	assertNothingStored(t, e, "big")
}

func TestUpload_FileJustOverLimitRejected(t *testing.T) {
	e := newBoundedEnv(t, 1024)
	body, ct := uploadSpec{name: "big", content: []byte(strings.Repeat("x", 1025))}.body(t)

	rec, _ := doCountedUpload(e.router(), body.Bytes(), ct, int64(body.Len()))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	assertNothingStored(t, e, "big")
}

func TestUpload_OversizeFormFieldsRejected(t *testing.T) {
	e := newBoundedEnv(t, 1024)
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

	rec, _ := doCountedUpload(e.router(), body.Bytes(), mw.FormDataContentType(), -1)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	assertNothingStored(t, e, "big")
}

func TestUpload_FileAtLimitAccepted(t *testing.T) {
	e := newBoundedEnv(t, 1024)
	content := strings.Repeat("x", 1024)
	router := e.router()
	mustUpload(t, router, uploadSpec{name: "fits", content: []byte(content)})

	rec := get(router, "/pypi/main/files/fits/fits-1.0.0.tar.gz", "kurra_test")
	if rec.Body.String() != content {
		t.Fatalf("stored file is %d bytes, want 1024", rec.Body.Len())
	}
}

// The upload body is streamed to a temporary file, not held in memory: a
// large file passes through and comes back identical.
func TestUpload_LargeFileStreamsThrough(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	content := bytes.Repeat([]byte("0123456789abcdef"), 2<<20) // 32 MiB
	mustUpload(t, router, uploadSpec{name: "large", content: content})

	rec := get(router, "/pypi/main/files/large/large-1.0.0.tar.gz", "kurra_test")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), content) {
		t.Fatalf("large file: status = %d, %d bytes back, want %d identical", rec.Code, rec.Body.Len(), len(content))
	}
}
