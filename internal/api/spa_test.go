package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
)

func spaFS(marker string) fstest.MapFS {
	return fstest.MapFS{
		"index.html":    {Data: []byte("index-" + marker)},
		"assets/app.js": {Data: []byte("js-" + marker)},
	}
}

func spaGet(e *gin.Engine, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestSPARoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	e := gin.New()
	registerSPARoutes(e, spaFS("app"))

	tests := []struct {
		path, want string
	}{
		{"/dashboard/", "index-app"},
		{"/dashboard/sign-in", "index-app"},
		{"/dashboard/registry/upstreams", "index-app"},
		{"/dashboard/assets/app.js", "js-app"},
	}
	for _, tt := range tests {
		w := spaGet(e, tt.path)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tt.want) {
			t.Errorf("GET %s = %d %q, want 200 containing %q", tt.path, w.Code, w.Body.String(), tt.want)
		}
	}
}

func TestSPARoutes_Off(t *testing.T) {
	gin.SetMode(gin.TestMode)

	e := gin.New()
	registerSPARoutes(e, nil)
	if w := spaGet(e, "/dashboard/"); w.Code != http.StatusNotFound {
		t.Errorf("/dashboard/ with no console = %d, want 404", w.Code)
	}
}

func TestSPARoutes_StrictAssets(t *testing.T) {
	gin.SetMode(gin.TestMode)

	e := gin.New()
	registerSPARoutes(e, spaFS("app"))

	// A missing asset is a real 404 ...
	if w := spaGet(e, "/dashboard/assets/missing.js"); w.Code != http.StatusNotFound {
		t.Errorf("GET /dashboard/assets/missing.js = %d, want 404", w.Code)
	}
	// ... and a client-side route with a dot outside assets/ still gets index.html.
	if w := spaGet(e, "/dashboard/packages/v1.2"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "index-app") {
		t.Errorf("GET /dashboard/packages/v1.2 = %d %q, want 200 index-app", w.Code, w.Body.String())
	}
}

func TestLegacyDashboardRedirect(t *testing.T) {
	gin.SetMode(gin.TestMode)

	e := gin.New()
	registerSPARoutes(e, spaFS("app"))
	registerLegacyDashboardRedirect(e)

	tests := []struct {
		from, to string
	}{
		{"/dashboard-new", "/dashboard/"},
		{"/dashboard-new/", "/dashboard/"},
		{"/dashboard-new/packages", "/dashboard/packages"},
		{"/dashboard-new/sign-in?next=/dashboard-new/packages", "/dashboard/sign-in?next=/dashboard-new/packages"},
		{"/dashboard-new/packages/a%2Fb?q=x&y=1", "/dashboard/packages/a%2Fb?q=x&y=1"},
		// Whatever the path holds, the target stays under /dashboard on this origin.
		{"/dashboard-new//evil.example", "/dashboard/evil.example"},
	}
	for _, tt := range tests {
		w := spaGet(e, tt.from)
		if w.Code != http.StatusMovedPermanently {
			t.Errorf("GET %s = %d, want 301", tt.from, w.Code)
		}
		if got := w.Header().Get("Location"); got != tt.to {
			t.Errorf("GET %s Location = %q, want %q", tt.from, got, tt.to)
		}
	}

	// Never matches a different prefix that merely starts the same way.
	if w := spaGet(e, "/dashboard-newer/"); w.Code != http.StatusNotFound {
		t.Errorf("GET /dashboard-newer/ = %d, want 404", w.Code)
	}
}
