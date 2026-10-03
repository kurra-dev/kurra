package helmvirtual

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
)

func TestHelmClassic_UploadThenIndexThenDownload(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	deps.HelmCharts = newFakeHelmChartStore()
	registerFakeHelmRegistry(t, registries)

	chartYAML := "name: mychart\nversion: 0.1.0\ndescription: a test chart\n"
	archive := buildTestChartArchive(t, chartYAML)
	body, contentType := multipartChartBody(t, "mychart-0.1.0.tgz", archive)

	adminEngine := api.NewRouter(apiDeps(deps))
	uploadReq := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/helm-registries/r1/charts", body)
	uploadReq.Header.Set("Authorization", "Bearer cg_test")
	uploadReq.Header.Set("Content-Type", contentType)
	uploadRec := httptest.NewRecorder()
	adminEngine.ServeHTTP(uploadRec, uploadReq)
	if uploadRec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, want 201, body = %s", uploadRec.Code, uploadRec.Body.String())
	}

	classicRouter := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	indexReq := httptest.NewRequest(http.MethodGet, "/index.yaml", nil)
	indexReq.Host = "charts.test"
	indexReq.SetBasicAuth("ignored", "cg_test")
	indexRec := httptest.NewRecorder()
	classicRouter.ServeHTTP(indexRec, indexReq)
	if indexRec.Code != http.StatusOK {
		t.Fatalf("index status = %d, want 200, body = %s", indexRec.Code, indexRec.Body.String())
	}
	if !bytes.Contains(indexRec.Body.Bytes(), []byte("mychart")) || !bytes.Contains(indexRec.Body.Bytes(), []byte("0.1.0")) {
		t.Fatalf("expected index.yaml to list the uploaded chart, got: %s", indexRec.Body.String())
	}

	downloadReq := httptest.NewRequest(http.MethodGet, "/charts/mychart/0.1.0.tgz", nil)
	downloadReq.Host = "charts.test"
	downloadReq.SetBasicAuth("ignored", "cg_test")
	downloadRec := httptest.NewRecorder()
	classicRouter.ServeHTTP(downloadRec, downloadReq)
	if downloadRec.Code != http.StatusOK || !bytes.Equal(downloadRec.Body.Bytes(), archive) {
		t.Fatalf("download status = %d, body matches = %v", downloadRec.Code, bytes.Equal(downloadRec.Body.Bytes(), archive))
	}
}

func TestHelmClassic_IndexRequiresAuth(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	deps.HelmCharts = newFakeHelmChartStore()
	registerFakeHelmRegistry(t, registries)

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/index.yaml", nil)
	req.Host = "charts.test"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestHelmClassic_RejectsCrossTenantToken guards the gap
// the architecture doc documents fixing: a valid token for tenant t1 must
// not authenticate against a virtual Helm registry's classic index.yaml
// route when the registry belongs to a different tenant (t2), purely
// because Host-header routing resolved to it.
func TestHelmClassic_RejectsCrossTenantToken(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	deps.HelmCharts = newFakeHelmChartStore()
	if _, err := registries.CreateRegistry(context.Background(), "t2", "internal-charts", "charts.test"); err != nil {
		t.Fatalf("CreateRegistry: %v", err)
	}

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/index.yaml", nil)
	req.Host = "charts.test"
	req.SetBasicAuth("ignored", "cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

func TestHelmClassic_DownloadUnknownChart404(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	deps.HelmCharts = newFakeHelmChartStore()
	registerFakeHelmRegistry(t, registries)

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	req := httptest.NewRequest(http.MethodGet, "/charts/nope/9.9.9.tgz", nil)
	req.Host = "charts.test"
	req.SetBasicAuth("ignored", "cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}
