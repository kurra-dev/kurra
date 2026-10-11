package pypihosted_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/pypipackage"
)

func getSimple(e *env, accept string) *httptest.ResponseRecorder {
	return doRequest(e.router(), http.MethodGet, "/pypi/main/simple/my-package/", "kurra_test", accept)
}

// pip and uv reject the index unless the Content-Type is a
// PEP 691 type or text/html.
func TestSimpleIndex_ContentNegotiation(t *testing.T) {
	e := newEnv(t)
	mustUpload(t, e.router(), uploadSpec{name: "My-Package", content: []byte("sdist-bytes")})

	const json1 = "application/vnd.pypi.simple.v1+json"
	const html1 = "application/vnd.pypi.simple.v1+html"
	tests := []struct {
		name, accept string
		wantStatus   int
		wantType     string
	}{
		{"no accept", "", 200, json1},
		{"wildcard", "*/*", 200, json1},
		{"pip", json1 + ", " + html1 + ";q=0.1, text/html;q=0.01", 200, json1},
		{"uv", json1 + ", " + html1 + ";q=0.2, text/html;q=0.01", 200, json1},
		{"latest json", "application/vnd.pypi.simple.latest+json", 200, json1},
		{"v1 html", html1, 200, html1},
		{"text/html", "text/html", 200, "text/html; charset=utf-8"},
		{"html preferred by q", json1 + ";q=0.1, text/html", 200, "text/html; charset=utf-8"},
		{"json refused by q=0", json1 + ";q=0, text/html", 200, "text/html; charset=utf-8"},
		{"unacceptable", "image/png", http.StatusNotAcceptable, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := getSimple(e, tc.accept)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus != http.StatusOK {
				return
			}
			if got := rec.Header().Get("Content-Type"); got != tc.wantType {
				t.Fatalf("Content-Type = %q, want %q", got, tc.wantType)
			}
			if rec.Header().Get("Vary") != "Accept" {
				t.Fatalf("Vary = %q, want Accept", rec.Header().Get("Vary"))
			}
		})
	}
}

func TestSimpleIndex_HTMLIsPEP503(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{name: "My-Package", content: []byte("sdist-bytes"), edit: set("requires_python", ">=3.8")})
	wheel := buildWheel(t, "My_Package", "1.0.0", ">=3.8")
	mustUpload(t, router, uploadSpec{name: "My-Package", filetype: "bdist_wheel", content: wheel})

	body := getSimple(e, "text/html").Body.String()
	for _, want := range []string{
		// The page names the project by its normalized name, as Warehouse
		// and the mirror do.
		"<h1>Links for my-package</h1>",
		`href="` + publicBase + `/pypi/main/files/my-package/My-Package-1.0.0.tar.gz#sha256=`,
		">My-Package-1.0.0.tar.gz</a>",
		`name="pypi:repository-version" content="1.0"`,
		// requires-python is HTML-escaped, and a wheel advertises its core metadata.
		`data-requires-python="&gt;=3.8"`,
		`data-core-metadata="sha256=`,
		`data-dist-info-metadata="sha256=`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("HTML index missing %q:\n%s", want, body)
		}
	}
}

// A project name that is not normalized is redirected to the canonical URL
// of the same registry, and an invalid one is a 404.
func TestSimpleIndex_RedirectsNonNormalizedNameWithinRegistry(t *testing.T) {
	e := newEnv(t)
	rec := get(e.router(), "/pypi/main/simple/My_Package/", "kurra_test")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/pypi/main/simple/my-package/" {
		t.Fatalf("status = %d, Location = %q, want 301 to /pypi/main/simple/my-package/", rec.Code, rec.Header().Get("Location"))
	}
	if rec := get(e.router(), "/pypi/main/simple/-bad/", "kurra_test"); rec.Code != http.StatusNotFound {
		t.Fatalf("invalid name: status = %d, want 404", rec.Code)
	}
}

// failingReadStore fails lookups the way a Postgres outage would.
type failingReadStore struct {
	*fakeStore
	failPackage, failFiles bool
}

func (f failingReadStore) GetPackage(ctx context.Context, tenantID, registryID, name string) (pypipackage.Package, error) {
	if f.failPackage {
		return pypipackage.Package{}, errors.New("db down")
	}
	return f.fakeStore.GetPackage(ctx, tenantID, registryID, name)
}

func (f failingReadStore) ListFiles(ctx context.Context, tenantID, registryID, name string) ([]pypipackage.File, error) {
	if f.failFiles {
		return nil, errors.New("db down")
	}
	return f.fakeStore.ListFiles(ctx, tenantID, registryID, name)
}

func (f failingReadStore) GetFile(ctx context.Context, tenantID, registryID, name, filename string) (pypipackage.File, error) {
	if f.failPackage {
		return pypipackage.File{}, errors.New("db down")
	}
	return f.fakeStore.GetFile(ctx, tenantID, registryID, name, filename)
}

// A failed lookup is a 502, never a 404 and never a fetch from pypi.org,
// which could serve a public namesake of a hosted project.
func TestHostedLookupFailure_Is502AndNeverReachesUpstream(t *testing.T) {
	e := newEnv(t)
	router := e.router()
	mustUpload(t, router, uploadSpec{})

	for _, tc := range []struct {
		name  string
		store failingReadStore
		path  string
	}{
		{"index, project lookup", failingReadStore{fakeStore: e.packages, failPackage: true}, "/pypi/main/simple/my-package/"},
		{"index, file listing", failingReadStore{fakeStore: e.packages, failFiles: true}, "/pypi/main/simple/my-package/"},
		{"file lookup", failingReadStore{fakeStore: e.packages, failPackage: true}, "/pypi/main/files/my-package/my-package-1.0.0.tar.gz"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e.handler.Store = tc.store
			if rec := get(router, tc.path, "kurra_test"); rec.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502", rec.Code)
			}
			if n := e.upstreamHits.Load(); n != 0 {
				t.Fatalf("upstream received %d requests, want 0", n)
			}
		})
	}
}
