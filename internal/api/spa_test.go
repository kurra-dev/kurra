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

	both := gin.New()
	registerSPARoutes(both, spaFS("old"))
	registerStrictSPARoutesAt(both, "/dashboard-new", spaFS("new"))

	tests := []struct {
		path, want string
	}{
		{"/dashboard/", "index-old"},
		{"/dashboard/upstreams", "index-old"},
		{"/dashboard/assets/app.js", "js-old"},
		{"/dashboard-new/", "index-new"},
		{"/dashboard-new/registry/upstreams", "index-new"},
		{"/dashboard-new/assets/app.js", "js-new"},
	}
	for _, tt := range tests {
		w := spaGet(both, tt.path)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tt.want) {
			t.Errorf("GET %s = %d %q, want 200 containing %q", tt.path, w.Code, w.Body.String(), tt.want)
		}
	}
}

func TestSPARoutes_OldConsoleOff(t *testing.T) {
	gin.SetMode(gin.TestMode)

	e := gin.New()
	registerSPARoutes(e, nil)
	registerSPARoutesAt(e, "/dashboard-new", spaFS("new"))
	if w := spaGet(e, "/dashboard/"); w.Code != http.StatusNotFound {
		t.Errorf("/dashboard/ with console off = %d, want 404", w.Code)
	}
	if w := spaGet(e, "/dashboard-new/"); w.Code != http.StatusOK {
		t.Errorf("/dashboard-new/ = %d, want 200", w.Code)
	}
}

func TestSPARoutes_StrictAssets(t *testing.T) {
	gin.SetMode(gin.TestMode)

	both := gin.New()
	registerSPARoutes(both, spaFS("old"))
	registerStrictSPARoutesAt(both, "/dashboard-new", spaFS("new"))

	// A missing asset is a real 404 under /dashboard-new ...
	if w := spaGet(both, "/dashboard-new/assets/missing.js"); w.Code != http.StatusNotFound {
		t.Errorf("GET /dashboard-new/assets/missing.js = %d, want 404", w.Code)
	}
	// ... a client-side route with a dot outside assets/ still gets index.html ...
	if w := spaGet(both, "/dashboard-new/packages/v1.2"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "index-new") {
		t.Errorf("GET /dashboard-new/packages/v1.2 = %d %q, want 200 index-new", w.Code, w.Body.String())
	}
	// ... and /dashboard is unchanged: the fallback still serves index.html.
	if w := spaGet(both, "/dashboard/assets/missing.js"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "index-old") {
		t.Errorf("GET /dashboard/assets/missing.js = %d %q, want 200 index-old", w.Code, w.Body.String())
	}
}
