package npmhosted_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/npmhosted"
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

func newBoundedNpmRouter(t *testing.T, maxTarball int64) (http.Handler, *fakeNpmPackageStore) {
	t.Helper()
	deps, packages := newNpmPublishTestDeps(t)
	ext := deps.NpmHosted.(*npmhosted.Handler)
	ext.MaxPublishBytes = maxTarball
	return api.NewRouter(deps), packages
}

func doCountedNpmPut(router http.Handler, path string, body io.Reader, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: body}
	req := httptest.NewRequest(http.MethodPut, path, cr)
	req.ContentLength = contentLength
	req.Header.Set("Authorization", "Bearer kurra_test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec, cr
}

func assertNpm413(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413; body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error == "" {
		t.Fatalf("413 body = %q, want npm {\"error\": ...} JSON", rec.Body.String())
	}
}

func TestNpmPublish_OversizeContentLengthRejectedBeforeReading(t *testing.T) {
	router, packages := newBoundedNpmRouter(t, 1024)
	payload := buildNpmPublishBody("big", "1.0.0", strings.Repeat("x", 64<<20))

	rec, cr := doCountedNpmPut(router, "/npm/main/big", bytes.NewReader(payload), int64(len(payload)))
	assertNpm413(t, rec)
	if cr.n != 0 {
		t.Fatalf("handler read %d body bytes despite an oversize Content-Length", cr.n)
	}
	if _, err := packages.GetPackage(t.Context(), "t1", hostedID, "big"); err == nil {
		t.Fatal("oversize publish created a package")
	}
}

func TestNpmPublish_OversizeChunkedBodyStopsAtLimit(t *testing.T) {
	router, packages := newBoundedNpmRouter(t, 1024)
	payload := buildNpmPublishBody("big", "1.0.0", strings.Repeat("x", 64<<20))

	rec, cr := doCountedNpmPut(router, "/npm/main/big", bytes.NewReader(payload), -1)
	assertNpm413(t, rec)
	// The body limit is the encoded tarball limit plus the 16 MiB metadata
	// allowance; reading must stop just past it, not at the 85 MiB body.
	if limit := int64(17 << 20); cr.n > limit {
		t.Fatalf("handler read %d body bytes, want at most %d", cr.n, limit)
	}
	if _, err := packages.GetPackage(t.Context(), "t1", hostedID, "big"); err == nil {
		t.Fatal("oversize publish created a package")
	}
}

func TestNpmPublish_DecodedTarballOverLimitRejected(t *testing.T) {
	router, packages := newBoundedNpmRouter(t, 1024)
	// Small JSON body, but the decoded tarball is over the 1 KiB limit.
	rec := doNpmRequest(router, http.MethodPut, "/npm/main/big", "kurra_test", buildNpmPublishBody("big", "1.0.0", strings.Repeat("x", 1025)))
	assertNpm413(t, rec)
	if _, err := packages.GetPackage(t.Context(), "t1", hostedID, "big"); err == nil {
		t.Fatal("oversize tarball created a package")
	}
}

func TestNpmPublish_TarballAtLimitAccepted(t *testing.T) {
	for _, size := range []int{1022, 1023, 1024} { // every base64 padding length
		router, _ := newBoundedNpmRouter(t, 1024)
		rec := doNpmRequest(router, http.MethodPut, "/npm/main/fits", "kurra_test", buildNpmPublishBody("fits", "1.0.0", strings.Repeat("x", size)))
		if rec.Code != http.StatusCreated {
			t.Fatalf("size %d: status = %d, body = %s", size, rec.Code, rec.Body.String())
		}
		rec = doNpmRequest(router, http.MethodGet, "/npm/main/fits/-/fits-1.0.0.tgz", "kurra_test", nil)
		if rec.Body.Len() != size {
			t.Fatalf("size %d: stored tarball is %d bytes", size, rec.Body.Len())
		}
	}
}

func TestNpmDistTag_OversizeBodyRejected(t *testing.T) {
	router, _ := newBoundedNpmRouter(t, 1024)
	body := `"` + strings.Repeat("1", 64<<10) + `"`
	rec, cr := doCountedNpmPut(router, "/npm/main/-/package/left-pad/dist-tags/beta", strings.NewReader(body), -1)
	assertNpm413(t, rec)
	if cr.n > 8<<10 {
		t.Fatalf("dist-tag handler read %d body bytes", cr.n)
	}
}
