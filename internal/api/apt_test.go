package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/usage/usagetest"
)

func aptTestDeps() Deps {
	return Deps{Gateway: cache.New(registry.NewManager(), nil), Usage: &usagetest.Store{}}
}

func TestAptHandler_UnknownRegistry(t *testing.T) {
	handler := aptHandler(aptTestDeps())

	req := httptest.NewRequest(http.MethodGet, "/apt/nonexistent/dists/bookworm/InRelease", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "path", Value: "/nonexistent/dists/bookworm/InRelease"}}
	withTestPrincipal(c)
	callHandler(c, handler)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestAptHandler_RejectsPathTraversal(t *testing.T) {
	handler := aptHandler(aptTestDeps())

	req := httptest.NewRequest(http.MethodGet, "/apt/debian/../../etc/passwd", nil)
	rec := httptest.NewRecorder()
	c := newTestContext(rec, req)
	c.Params = gin.Params{{Key: "path", Value: "/debian/../../etc/passwd"}}
	withTestPrincipal(c)
	callHandler(c, handler)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestAptHandler_RejectsMissingSlugOrPath(t *testing.T) {
	handler := aptHandler(aptTestDeps())

	for _, path := range []string{"/debian", "/debian/", "/"} {
		req := httptest.NewRequest(http.MethodGet, "/apt"+path, nil)
		rec := httptest.NewRecorder()
		c := newTestContext(rec, req)
		c.Params = gin.Params{{Key: "path", Value: path}}
		withTestPrincipal(c)
		callHandler(c, handler)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("path %q: status = %d, want 400", path, rec.Code)
		}
	}
}
