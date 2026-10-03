package helmvirtual

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/helmchart"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstream"
)

func TestHostnameQuota_BlocksAtLimitAcrossUpstreamsAndHelmRegistries(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	deps.Tenancy = newFakeTenancyStore(tenancy.Tenant{ID: "t1", MaxUpstreams: 2})
	adminTokenFor(&deps)
	deps.Upstreams = newFakeUpstreamStore()

	// One existing mirror upstream + one existing virtual registry already
	// counts as 2 — a tenant capped at 2 should be blocked from either
	// kind, since they share one quota.
	deps.Upstreams.(*fakeUpstreamStore).byHostname["mirror.test"] = upstream.Upstream{ID: "u1", TenantID: "t1", Hostname: "mirror.test", UpstreamHost: "registry-1.docker.io", Ecosystem: "docker"}
	if _, err := registries.CreateRegistry(context.Background(), "t1", "existing", "existing.test"); err != nil {
		t.Fatalf("seed CreateRegistry: %v", err)
	}

	router := api.NewRouter(apiDeps(deps))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/helm-registries", strings.NewReader(`{"name":"new","hostname":"new.test"}`))
	req.Header.Set("Authorization", "Bearer cg_test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

func TestHostnameQuota_AllowsBelowLimit(t *testing.T) {
	deps, _, _ := newHelmRegistryTestDeps(t)
	deps.Tenancy = newFakeTenancyStore(tenancy.Tenant{ID: "t1", MaxUpstreams: 5})
	adminTokenFor(&deps)

	router := api.NewRouter(apiDeps(deps))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/helm-registries", strings.NewReader(`{"name":"new","hostname":"new.test"}`))
	req.Header.Set("Authorization", "Bearer cg_test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
}

func TestHostnameQuota_ZeroMaxUpstreamsMeansUnlimited(t *testing.T) {
	deps, _, _ := newHelmRegistryTestDeps(t)
	deps.Tenancy = newFakeTenancyStore(tenancy.Tenant{ID: "t1", MaxUpstreams: 0})
	adminTokenFor(&deps)

	router := api.NewRouter(apiDeps(deps))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/helm-registries", strings.NewReader(`{"name":"new","hostname":"new.test"}`))
	req.Header.Set("Authorization", "Bearer cg_test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateHelmRegistry_RejectsInvalidHostname(t *testing.T) {
	deps, _, _ := newHelmRegistryTestDeps(t)
	deps.Tenancy = newFakeTenancyStore(tenancy.Tenant{ID: "t1", MaxUpstreams: 5})
	adminTokenFor(&deps)

	router := api.NewRouter(apiDeps(deps))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/t1/helm-registries", strings.NewReader(`{"name":"new","hostname":"https://has a space"}`))
	req.Header.Set("Authorization", "Bearer cg_test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestHelmIndex_CachedWithinTTL(t *testing.T) {
	deps, registries, _ := newHelmRegistryTestDeps(t)
	chartStore := &countingHelmChartStore{fakeHelmChartStore: newFakeHelmChartStore()}
	deps.HelmCharts = chartStore
	registerFakeHelmRegistry(t, registries)

	router := api.NewHostRouter(apiDeps(deps), http.NotFoundHandler())
	get := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/index.yaml", nil)
		req.Host = "charts.test"
		req.SetBasicAuth("ignored", "cg_test")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	if rec := get(); rec.Code != http.StatusOK {
		t.Fatalf("first request status = %d", rec.Code)
	}
	if rec := get(); rec.Code != http.StatusOK {
		t.Fatalf("second request status = %d", rec.Code)
	}
	if chartStore.listCalls != 1 {
		t.Fatalf("expected exactly 1 ListCharts call (second should be a cache hit), got %d", chartStore.listCalls)
	}
}

// countingHelmChartStore wraps fakeHelmChartStore to count ListCharts
// calls, so TestHelmIndex_CachedWithinTTL can assert the second request
// was served from indexCache rather than re-scanning.
type countingHelmChartStore struct {
	*fakeHelmChartStore
	listCalls int
}

func (c *countingHelmChartStore) ListCharts(ctx context.Context, registryID string) ([]helmchart.Chart, error) {
	c.listCalls++
	return c.fakeHelmChartStore.ListCharts(ctx, registryID)
}
