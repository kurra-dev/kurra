package nugethosted_test

import (
	"archive/zip"
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/nugethosted"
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

func newBoundedNuGetRouter(t *testing.T, maxPush int64) (http.Handler, *nugethosted.Handler) {
	t.Helper()
	deps := newNuGetPublishTestDeps(t, true)
	ext := deps.NuGetHosted.(*nugethosted.Handler)
	ext.MaxPushBytes = maxPush
	return api.NewRouter(deps), ext
}

func buildPushBody(t *testing.T, nupkg []byte) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("package", "package.nupkg")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(nupkg); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return body.Bytes(), mw.FormDataContentType()
}

func doCountedPush(router http.Handler, body []byte, contentType string, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPut, "/nuget/v3/push", cr)
	req.ContentLength = contentLength
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec, cr
}

func assertNuGetStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

// assertNuGetPushMissing checks the store directly: a GET for an unknown
// id would fall through to the nuget.org mirror.
func assertNuGetPushMissing(t *testing.T, ext *nugethosted.Handler, id string) {
	t.Helper()
	if _, err := ext.Store.GetVersion(t.Context(), "t1", id, "1.0.0"); err == nil {
		t.Fatal("oversize package was stored")
	}
}

// paddedNupkg is a valid .nupkg whose description is n bytes long.
func paddedNupkg(t *testing.T, id string, n int) []byte {
	t.Helper()
	return buildNupkgWithDescription(t, id, "1.0.0", strings.Repeat("x", n))
}

func TestNuGetPush_OversizeContentLengthRejectedBeforeReading(t *testing.T) {
	router, ext := newBoundedNuGetRouter(t, 1024)
	body, ct := buildPushBody(t, append(buildNupkg(t, "Acme.Big", "1.0.0"), make([]byte, 32<<20)...))

	rec, cr := doCountedPush(router, body, ct, int64(len(body)))
	assertNuGetStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n != 0 {
		t.Fatalf("handler read %d body bytes despite an oversize Content-Length", cr.n)
	}
	assertNuGetPushMissing(t, ext, "acme.big")
}

func TestNuGetPush_OversizeChunkedBodyStopsAtLimit(t *testing.T) {
	router, ext := newBoundedNuGetRouter(t, 1024)
	body, ct := buildPushBody(t, append(buildNupkg(t, "Acme.Big", "1.0.0"), make([]byte, 32<<20)...))

	rec, cr := doCountedPush(router, body, ct, -1)
	assertNuGetStatus(t, rec, http.StatusRequestEntityTooLarge)
	if cr.n > 1<<20 {
		t.Fatalf("handler read %d body bytes, want well under 1 MiB", cr.n)
	}
	assertNuGetPushMissing(t, ext, "acme.big")
}

func TestNuGetPush_PackageJustOverLimitRejected(t *testing.T) {
	nupkg := paddedNupkg(t, "Acme.Big", 2000)
	router, ext := newBoundedNuGetRouter(t, int64(len(nupkg)-1))
	body, ct := buildPushBody(t, nupkg)

	rec, _ := doCountedPush(router, body, ct, -1)
	assertNuGetStatus(t, rec, http.StatusRequestEntityTooLarge)
	assertNuGetPushMissing(t, ext, "acme.big")
}

func TestNuGetPush_PackageAtLimitAccepted(t *testing.T) {
	nupkg := paddedNupkg(t, "Acme.Fits", 2000)
	router, ext := newBoundedNuGetRouter(t, int64(len(nupkg)))
	body, ct := buildPushBody(t, nupkg)

	rec, _ := doCountedPush(router, body, ct, int64(len(body)))
	assertNuGetStatus(t, rec, http.StatusCreated)
	v, err := ext.Store.GetVersion(t.Context(), "t1", "acme.fits", "1.0.0")
	if err != nil || v.SizeBytes != int64(len(nupkg)) {
		t.Fatalf("stored version = %+v, err = %v; want %d bytes", v, err, len(nupkg))
	}
}

// A small .nupkg whose .nuspec inflates far past the nuspec cap is
// refused without decoding it.
func TestNuGetPush_NuspecInflationBombRejected(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("Acme.Bomb.nuspec")
	if err != nil {
		t.Fatalf("create nuspec entry: %v", err)
	}
	if _, err := w.Write([]byte(`<?xml version="1.0"?><package><metadata><id>Acme.Bomb</id><version>1.0.0</version><description>`)); err != nil {
		t.Fatalf("write nuspec: %v", err)
	}
	if _, err := w.Write(bytes.Repeat([]byte("x"), 64<<20)); err != nil {
		t.Fatalf("write nuspec: %v", err)
	}
	if _, err := w.Write([]byte(`</description></metadata></package>`)); err != nil {
		t.Fatalf("write nuspec: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	if buf.Len() > 1<<20 {
		t.Fatalf("bomb compressed to %d bytes, want under 1 MiB", buf.Len())
	}

	router, ext := newBoundedNuGetRouter(t, 1<<20)
	body, ct := buildPushBody(t, buf.Bytes())
	rec, _ := doCountedPush(router, body, ct, int64(len(body)))
	assertNuGetStatus(t, rec, http.StatusBadRequest)
	assertNuGetPushMissing(t, ext, "acme.bomb")
}
