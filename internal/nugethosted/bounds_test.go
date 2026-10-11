package nugethosted_test

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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

func doCountedPush(e *env, body []byte, contentType string, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPut, hostedURL+"/v3/push", cr)
	req.ContentLength = contentLength
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-NuGet-ApiKey", "kurra_test")
	rec := httptest.NewRecorder()
	e.router().ServeHTTP(rec, req)
	return rec, cr
}

// assertNotPublished checks the store directly, so a missing package is not
// confused with a refused read.
func assertNotPublished(t *testing.T, e *env, id string) {
	t.Helper()
	if _, _, err := e.packages.GetVersion(t.Context(), e.tenant, e.hosted, id, "1.0.0"); err == nil {
		t.Fatal("the package was stored")
	}
}

// paddedNupkg is a valid .nupkg whose description is n bytes long.
func paddedNupkg(t *testing.T, id string, n int) []byte {
	t.Helper()
	return buildNupkg(t, pkgOpts{id: id, version: "1.0.0", description: strings.Repeat("x", n)})
}

func TestPush_OversizeContentLengthRejectedBeforeReading(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.handler.MaxPushBytes = 1024
		body, ct := multipartBody(t, "package", append(simple(t, "Acme.Big", "1.0.0"), make([]byte, 32<<20)...))
		rec, cr := doCountedPush(e, body, ct, int64(len(body)))
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		if cr.n != 0 {
			t.Fatalf("handler read %d body bytes despite an oversize Content-Length", cr.n)
		}
		assertNotPublished(t, e, "Acme.Big")
	})
}

func TestPush_OversizeChunkedBodyStopsAtLimit(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		e.handler.MaxPushBytes = 1024
		body, ct := multipartBody(t, "package", append(simple(t, "Acme.Big", "1.0.0"), make([]byte, 32<<20)...))
		rec, cr := doCountedPush(e, body, ct, -1)
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		if cr.n > 1<<20 {
			t.Fatalf("handler read %d body bytes, want well under 1 MiB", cr.n)
		}
		assertNotPublished(t, e, "Acme.Big")
	})
}

func TestPush_PackageJustOverLimitRejected(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		nupkg := paddedNupkg(t, "Acme.Big", 2000)
		e.handler.MaxPushBytes = int64(len(nupkg) - 1)
		body, ct := multipartBody(t, "package", nupkg)
		rec, _ := doCountedPush(e, body, ct, -1)
		requireStatus(t, rec, http.StatusRequestEntityTooLarge)
		assertNotPublished(t, e, "Acme.Big")
	})
}

func TestPush_PackageAtLimitAccepted(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		nupkg := paddedNupkg(t, "Acme.Fits", 2000)
		e.handler.MaxPushBytes = int64(len(nupkg))
		body, ct := multipartBody(t, "package", nupkg)
		rec, _ := doCountedPush(e, body, ct, int64(len(body)))
		requireStatus(t, rec, http.StatusCreated)
		_, v, err := e.packages.GetVersion(t.Context(), e.tenant, e.hosted, "acme.fits", "1.0.0")
		if err != nil || v.SizeBytes != int64(len(nupkg)) {
			t.Fatalf("stored version = %+v, err = %v; want %d bytes", v, err, len(nupkg))
		}
	})
}

// A small .nupkg whose .nuspec inflates far past the nuspec cap is refused
// without decoding it, and nothing is left behind.
func TestPush_NuspecInflationBombRejected(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("Acme.Bomb.nuspec")
	if err != nil {
		t.Fatalf("create nuspec entry: %v", err)
	}
	for _, chunk := range [][]byte{
		[]byte(`<?xml version="1.0"?><package><metadata><id>Acme.Bomb</id><version>1.0.0</version><authors>a</authors><description>`),
		bytes.Repeat([]byte("x"), 64<<20),
		[]byte(`</description></metadata></package>`),
	} {
		if _, err := w.Write(chunk); err != nil {
			t.Fatalf("write nuspec: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	if buf.Len() > 1<<20 {
		t.Fatalf("bomb compressed to %d bytes, want under 1 MiB", buf.Len())
	}

	eachStore(t, func(t *testing.T, e *env) {
		dir := t.TempDir()
		t.Setenv("TMPDIR", dir)
		body, ct := multipartBody(t, "package", buf.Bytes())
		rec, _ := doCountedPush(e, body, ct, int64(len(body)))
		requireStatus(t, rec, http.StatusBadRequest)
		assertNotPublished(t, e, "Acme.Bomb")
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Fatalf("%d temporary files left behind", len(entries))
		}
	})
}
