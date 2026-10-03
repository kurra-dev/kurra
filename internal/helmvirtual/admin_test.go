package helmvirtual

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
)

// TestAdmin_UnlicensedOrgIsForbiddenFromAddingContent covers
// requireHostedRegistryLicensed's gate on the two routes that add content
// (create a registry, upload a chart) — see that function's doc.
func TestAdmin_UnlicensedOrgIsForbiddenFromAddingContent(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	deps.Deps.Entitlement = &fakeEntitlement{licensed: false}
	reg := registerFakeHelmRegistry(t, registries)
	router := api.NewRouter(apiDeps(deps))

	t.Run("create", func(t *testing.T) {
		body := strings.NewReader(`{"name":"charts","hostname":"charts.test"}`)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/helm-registries", body)
		req.Header.Set("Authorization", "Bearer cg_test")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("upload chart", func(t *testing.T) {
		archive := buildTestChartArchive(t, "name: mychart\nversion: 0.1.0\n")
		body, contentType := multipartChartBody(t, "mychart-0.1.0.tgz", archive)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/helm-registries/"+reg.ID+"/charts", body)
		req.Header.Set("Authorization", "Bearer cg_test")
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
		}
	})
}

// TestAdmin_UnlicensedOrgCanStillDeleteARegistry confirms removal is never
// gated: an organization whose license lapsed can still remove what it has.
func TestAdmin_UnlicensedOrgCanStillDeleteARegistry(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	adminTokenFor(&deps)
	deps.HelmCharts = newFakeHelmChartStore()
	deps.Deps.Entitlement = &fakeEntitlement{licensed: false}
	reg := registerFakeHelmRegistry(t, registries)
	router := api.NewRouter(apiDeps(deps))

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/tenants/t1/helm-registries/"+reg.ID, nil)
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/helm-registries/"+reg.ID, nil)
	req.Header.Set("Authorization", "Bearer cg_test")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

// TestAdmin_UploadChart_RejectsPathTraversal is the regression test for
// the security-audit finding that md.Name/md.Version — parsed from the
// uploaded archive's own embedded Chart.yaml, fully attacker-controlled —
// flowed straight into the storage key with no traversal check.
func TestAdmin_UploadChart_RejectsPathTraversal(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	reg := registerFakeHelmRegistry(t, registries)
	router := api.NewRouter(apiDeps(deps))

	upload := func(chartYAML string) *httptest.ResponseRecorder {
		archive := buildTestChartArchive(t, chartYAML)
		body, contentType := multipartChartBody(t, "evil-0.1.0.tgz", archive)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/helm-registries/"+reg.ID+"/charts", body)
		req.Header.Set("Authorization", "Bearer cg_test")
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	t.Run("traversal in name", func(t *testing.T) {
		rec := upload("name: ../../../etc/evil\nversion: 0.1.0\n")
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("traversal in version", func(t *testing.T) {
		rec := upload("name: mychart\nversion: ../../../0.1.0\n")
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422 (body: %s)", rec.Code, rec.Body.String())
		}
	})
}

// TestAdmin_UnlicensedOrgCanStillReadRegistriesAndCharts confirms the
// gate covers only the routes that add content — a downgraded
// organization's already-created registries and charts keep listing.
func TestAdmin_UnlicensedOrgCanStillReadRegistriesAndCharts(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	deps.HelmCharts = newFakeHelmChartStore()
	reg := registerFakeHelmRegistry(t, registries)

	// Create while licensed is implicit here (registerFakeHelmRegistry
	// writes directly into the fake store, bypassing the handler) —
	// this test only exercises the read routes.
	deps.Deps.Entitlement = &fakeEntitlement{licensed: false}
	router := api.NewRouter(apiDeps(deps))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/helm-registries", nil)
	req.Header.Set("Authorization", "Bearer cg_test")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/helm-registries/"+reg.ID+"/charts", nil)
	req.Header.Set("Authorization", "Bearer cg_test")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list charts status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
}
