package pypihosted_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/pypihosted"
	"github.com/kurra-dev/kurra/internal/pypipackage"
)

func getSimple(router http.Handler, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/pypi/simple/my-package/", nil)
	req.SetBasicAuth("__token__", "cg_test")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

// pip and uv reject the index unless the Content-Type is a
// PEP 691 type or text/html.
func TestPyPISimpleIndex_ContentNegotiation(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	router := api.NewRouter(deps)
	if rec := doUploadRequest(t, router, "cg_test", "My-Package", "1.0.0", "sdist-bytes"); rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}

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
			rec := getSimple(router, tc.accept)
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

func TestPyPISimpleIndex_HTMLIsPEP503(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	router := api.NewRouter(deps)
	doUploadRequest(t, router, "cg_test", "My-Package", "1.0.0", "sdist-bytes")

	body := getSimple(router, "text/html").Body.String()
	for _, want := range []string{
		"<h1>Links for My-Package</h1>",
		`href="http://example.com/pypi/files/my-package/My-Package-1.0.0.tar.gz#sha256=`,
		">My-Package-1.0.0.tar.gz</a>",
		`name="pypi:repository-version" content="1.0"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("HTML index missing %q:\n%s", want, body)
		}
	}
}

// failingReadStore fails every lookup the way a Postgres outage would.
type failingReadStore struct {
	*fakePyPIPackageStore
	failPackage, failFiles bool
}

func (f failingReadStore) GetPackage(ctx context.Context, tenantID, name string) (pypipackage.Package, error) {
	if f.failPackage {
		return pypipackage.Package{}, errors.New("db down")
	}
	return f.fakePyPIPackageStore.GetPackage(ctx, tenantID, name)
}

func (f failingReadStore) ListFiles(ctx context.Context, tenantID, name string) ([]pypipackage.File, error) {
	if f.failFiles {
		return nil, errors.New("db down")
	}
	return f.fakePyPIPackageStore.ListFiles(ctx, tenantID, name)
}

func (f failingReadStore) GetFile(ctx context.Context, tenantID, name, filename string) (pypipackage.File, error) {
	if f.failPackage {
		return pypipackage.File{}, errors.New("db down")
	}
	return f.fakePyPIPackageStore.GetFile(ctx, tenantID, name, filename)
}

// A failed hosted lookup must be answered, not reported as "not served":
// false makes the caller fetch the public mirror, which could serve a
// public namesake of a hosted project.
func TestPyPIHostedLookupFailure_IsNotServedFromMirror(t *testing.T) {
	deps := newPyPIPublishTestDeps(t, true)
	ext := deps.PyPIHosted.(*pypihosted.Handler)
	principal := auth.Principal{TenantID: "t1", OrganizationID: "org1"}

	for _, tc := range []struct {
		name  string
		store failingReadStore
		call  func(c *gin.Context) bool
	}{
		{"index, package lookup", failingReadStore{fakePyPIPackageStore: newFakePyPIPackageStore(), failPackage: true}, func(c *gin.Context) bool {
			return ext.ServeSimpleIndex(c, principal, "my-package")
		}},
		{"file, lookup", failingReadStore{fakePyPIPackageStore: newFakePyPIPackageStore(), failPackage: true}, func(c *gin.Context) bool {
			return ext.ServeFile(c, principal, "my-package", "my-package-1.0.0.tar.gz")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ext.Store = tc.store
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			if !tc.call(c) {
				t.Fatal("extension reported not-served, so the caller would fall through to the public mirror")
			}
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502", rec.Code)
			}
		})
	}

	t.Run("index, file listing", func(t *testing.T) {
		base := newFakePyPIPackageStore()
		ext.Store = base
		router := api.NewRouter(deps)
		if rec := doUploadRequest(t, router, "cg_test", "my-package", "1.0.0", "x"); rec.Code != http.StatusOK {
			t.Fatalf("upload status = %d", rec.Code)
		}
		ext.Store = failingReadStore{fakePyPIPackageStore: base, failFiles: true}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		if !ext.ServeSimpleIndex(c, principal, "my-package") || rec.Code != http.StatusBadGateway {
			t.Fatalf("served/status = %d, want served with 502", rec.Code)
		}
	})
}
