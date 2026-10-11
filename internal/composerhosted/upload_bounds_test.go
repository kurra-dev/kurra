package composerhosted_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

// leftoverTempFiles lists the upload temporary files still in dir.
func leftoverTempFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// withTempDir points the process's temporary directory at a fresh one, so a
// test can see which files an upload left behind.
func withTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

// A zip past the limit is a 413, whether Content-Length says so up front or
// the body is chunked and only the bytes give it away, and nothing is left
// on disk.
func TestUpload_OversizeIs413AndCleansUp(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		tmp := withTempDir(t)
		e.handler.MaxUploadBytes = 4 << 10
		router := e.router()
		zipBytes := buildZip(t, zipSpec{name: "acme/widgets", payload: incompressible(t, 64<<10)})

		// Declared length.
		rec := e.upload(t, router, e.hosted, "1.0.0", zipBytes)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("declared oversize: status = %d, body = %s", rec.Code, rec.Body.String())
		}

		// Unknown length: the bound applies as bytes arrive.
		body, contentType := uploadBody(t, "1.0.0", zipBytes)
		req := httptest.NewRequest(http.MethodPost, e.uploadPath(e.hosted), io.NopCloser(bytes.NewReader(body)))
		req.ContentLength = -1
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Authorization", "Bearer kurra_test")
		requireStatus(t, serve(router, req), http.StatusRequestEntityTooLarge)

		if left := leftoverTempFiles(t, tmp); len(left) != 0 {
			t.Fatalf("temporary files left behind: %v", left)
		}
		if e.blobs.Len() != 0 {
			t.Fatal("an oversize upload stored an object")
		}
		requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test"), http.StatusNotFound)
	})
}

// A zip exactly at the limit is accepted.
func TestUpload_ZipAtTheLimitIsAccepted(t *testing.T) {
	e := newEnv(t)
	zipBytes := pkgZip(t, "acme/widgets")
	e.handler.MaxUploadBytes = int64(len(zipBytes))
	requireStatus(t, e.upload(t, e.router(), e.hosted, "1.0.0", zipBytes), http.StatusCreated)
}

// The form fields around the zip are bounded too: a huge version field is
// refused without being held in memory.
func TestUpload_OversizeFormFieldIs413(t *testing.T) {
	e := newEnv(t)
	tmp := withTempDir(t)
	router := e.router()
	rec := e.upload(t, router, e.hosted, strings.Repeat("1", 200<<10), pkgZip(t, "acme/widgets"))
	requireStatus(t, rec, http.StatusRequestEntityTooLarge)
	if left := leftoverTempFiles(t, tmp); len(left) != 0 {
		t.Fatalf("temporary files left behind: %v", left)
	}
}

// Whatever the outcome, the temporary file is removed.
func TestUpload_TempFilesAreRemovedOnEveryOutcome(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		tmp := withTempDir(t)
		router := e.router()
		zipBytes := pkgZip(t, "acme/widgets")

		requireStatus(t, e.upload(t, router, e.hosted, "1.0.0", zipBytes), http.StatusCreated)               // success
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.0", zipBytes), http.StatusConflict)              // duplicate
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.1", []byte("not a zip")), http.StatusBadRequest) // invalid zip
		requireStatus(t, e.upload(t, router, e.hosted, "bad version", zipBytes), http.StatusBadRequest)      // invalid version
		requireStatus(t, e.upload(t, router, e.mirror, "1.0.2", zipBytes), http.StatusConflict)              // mirror
		store := flaky(e)
		store.failPut.Store(true)
		// New content, since an object already at the key is left alone.
		fresh := buildZip(t, zipSpec{name: "acme/widgets", payload: "new"})
		requireStatus(t, e.upload(t, router, e.hosted, "1.0.3", fresh), http.StatusInternalServerError) // storage failure

		if left := leftoverTempFiles(t, tmp); len(left) != 0 {
			t.Fatalf("temporary files left behind: %v", left)
		}
	})
}

// A malformed multipart body is a 400, not a panic or a hang.
func TestUpload_MalformedMultipart(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	for name, body := range map[string]string{
		"not multipart":     "just text",
		"truncated":         "--x\r\nContent-Disposition: form-data; name=\"version\"\r\n\r\n1.0.0",
		"zip without file":  "--x\r\nContent-Disposition: form-data; name=\"zip\"\r\n\r\ndata\r\n--x--\r\n",
		"unterminated part": "--x\r\nContent-Disposition: form-data; name=\"zip\"; filename=\"p.zip\"\r\n\r\nPK",
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, e.uploadPath(e.hosted), strings.NewReader(body))
			req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			req.Header.Set("Authorization", "Bearer kurra_test")
			rec := serve(router, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s; want 400", rec.Code, rec.Body.String())
			}
		})
	}
}

// Only the first "zip" file part is the package; a second one is not stored.
func TestUpload_SecondZipPartIsIgnored(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("version", "1.0.0")
	for _, content := range [][]byte{pkgZip(t, "acme/widgets"), pkgZip(t, "acme/other")} {
		part, err := mw.CreateFormFile("zip", "p.zip")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(content)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, e.uploadPath(e.hosted), &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer kurra_test")
	requireStatus(t, serve(router, req), http.StatusCreated)
	requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/widgets.json"), "kurra_test"), http.StatusOK)
	requireStatus(t, get(router, composerPath(hostedSlug, "p2/acme/other.json"), "kurra_test"), http.StatusNotFound)
}

// countingBody counts the bytes read from it.
type countingBody struct {
	r io.Reader
	n atomic.Int64
}

func (c *countingBody) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// An oversize body is refused after about the limit: the rest is never read.
func TestUpload_OversizeBodyIsNotReadToTheEnd(t *testing.T) {
	e := newEnv(t)
	e.handler.MaxUploadBytes = 8 << 10
	router := e.router()
	body, contentType := uploadBody(t, "1.0.0", buildZip(t, zipSpec{name: "acme/widgets", payload: incompressible(t, 4<<20)}))
	cb := &countingBody{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPost, e.uploadPath(e.hosted), cb)
	req.ContentLength = -1
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer kurra_test")
	requireStatus(t, serve(router, req), http.StatusRequestEntityTooLarge)
	if got := cb.n.Load(); got > 1<<20 {
		t.Fatalf("read %d bytes of a body past a %d byte limit", got, e.handler.MaxUploadBytes)
	}
}
