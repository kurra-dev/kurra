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
	registerSPARoutesAt(both, "/dashboard-new", spaFS("new"))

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

func TestSPARoutes_Disabled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	onlyOld := gin.New()
	registerSPARoutes(onlyOld, spaFS("old"))
	registerSPARoutesAt(onlyOld, "/dashboard-new", nil)
	if w := spaGet(onlyOld, "/dashboard-new/"); w.Code != http.StatusNotFound {
		t.Errorf("/dashboard-new/ with new console off = %d, want 404", w.Code)
	}
	if w := spaGet(onlyOld, "/dashboard/"); w.Code != http.StatusOK {
		t.Errorf("/dashboard/ = %d, want 200", w.Code)
	}

	onlyNew := gin.New()
	registerSPARoutes(onlyNew, nil)
	registerSPARoutesAt(onlyNew, "/dashboard-new", spaFS("new"))
	if w := spaGet(onlyNew, "/dashboard/"); w.Code != http.StatusNotFound {
		t.Errorf("/dashboard/ with console off = %d, want 404", w.Code)
	}
	if w := spaGet(onlyNew, "/dashboard-new/"); w.Code != http.StatusOK {
		t.Errorf("/dashboard-new/ = %d, want 200", w.Code)
	}
}
