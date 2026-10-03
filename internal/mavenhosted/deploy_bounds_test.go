package mavenhosted_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/mavenhosted"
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

func newBoundedMavenRouter(t *testing.T, maxDeploy int64) (http.Handler, *fakeMavenPackageStore) {
	t.Helper()
	deps, packages := newMavenHostedTestDeps(t, true)
	deps.MavenHosted.(*mavenhosted.Handler).MaxDeployBytes = maxDeploy
	return api.NewRouter(deps), packages
}

func doCountedMavenPut(router http.Handler, path string, body []byte, contentLength int64) (*httptest.ResponseRecorder, *countingReader) {
	cr := &countingReader{r: bytes.NewReader(body)}
	req := httptest.NewRequest(http.MethodPut, path, cr)
	req.ContentLength = contentLength
	req.SetBasicAuth("ignored", "cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec, cr
}

const boundedJarPath = "/maven/com/acme/big/1.0.0/big-1.0.0.jar"

// assertMavenFileMissing checks the store directly: a GET for an unknown
// artifact would fall through to the Maven Central mirror.
func assertMavenFileMissing(t *testing.T, packages *fakeMavenPackageStore) {
	t.Helper()
	if _, err := packages.GetFile(t.Context(), "t1", "com.acme", "big", "1.0.0", "com/acme/big/1.0.0/big-1.0.0.jar"); err == nil {
		t.Fatal("oversize file was deployed")
	}
}

func TestMavenDeploy_OversizeContentLengthRejectedBeforeReading(t *testing.T) {
	router, packages := newBoundedMavenRouter(t, 1024)
	body := make([]byte, 32<<20)

	rec, cr := doCountedMavenPut(router, boundedJarPath, body, int64(len(body)))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	if cr.n != 0 {
		t.Fatalf("handler read %d body bytes despite an oversize Content-Length", cr.n)
	}
	assertMavenFileMissing(t, packages)
}

func TestMavenDeploy_OversizeChunkedBodyStopsAtLimit(t *testing.T) {
	router, packages := newBoundedMavenRouter(t, 1024)
	body := make([]byte, 32<<20)

	rec, cr := doCountedMavenPut(router, boundedJarPath, body, -1)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	if cr.n > 1<<20 {
		t.Fatalf("handler read %d body bytes, want well under 1 MiB", cr.n)
	}
	assertMavenFileMissing(t, packages)
}

func TestMavenDeploy_FileJustOverLimitRejected(t *testing.T) {
	router, packages := newBoundedMavenRouter(t, 1024)
	body := make([]byte, 1025)

	rec, _ := doCountedMavenPut(router, boundedJarPath, body, -1)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	assertMavenFileMissing(t, packages)
}

func TestMavenDeploy_FileAtLimitAccepted(t *testing.T) {
	router, packages := newBoundedMavenRouter(t, 1024)
	body := bytes.Repeat([]byte("j"), 1024)

	rec, _ := doCountedMavenPut(router, boundedJarPath, body, int64(len(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", rec.Code, rec.Body.String())
	}
	f, err := packages.GetFile(t.Context(), "t1", "com.acme", "big", "1.0.0", "com/acme/big/1.0.0/big-1.0.0.jar")
	if err != nil || f.SizeBytes != 1024 {
		t.Fatalf("stored file = %+v, err = %v; want 1024 bytes", f, err)
	}
}

func TestMavenDeploy_OversizeSigstoreSiblingRejected(t *testing.T) {
	router, _ := newBoundedMavenRouter(t, 1024)
	body := make([]byte, 32<<20)

	rec, cr := doCountedMavenPut(router, boundedJarPath+".sigstore.json", body, -1)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (body: %s)", rec.Code, rec.Body.String())
	}
	if cr.n > 2<<20 {
		t.Fatalf("handler read %d body bytes, want at most the sigstore cap", cr.n)
	}
}
