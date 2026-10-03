package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/upstream"
)

// scopedUpstreamStore serves GetUpstream scoped to one tenant, like the real store.
type scopedUpstreamStore struct {
	upstream.Store
	tenant string
	rows   map[string]upstream.Upstream
}

func (f scopedUpstreamStore) GetUpstream(_ context.Context, tenantID, id string) (upstream.Upstream, error) {
	u, ok := f.rows[id]
	if !ok || tenantID != f.tenant {
		return upstream.Upstream{}, upstream.ErrNotFound
	}
	return u, nil
}

func TestArtifactUpstreamResolver(t *testing.T) {
	store := scopedUpstreamStore{tenant: "t1", rows: map[string]upstream.Upstream{
		"u-hub":  {ID: "u-hub", Name: "my hub mirror", Hostname: "hub.kurra.test", UpstreamHost: "registry-1.docker.io", Ecosystem: "docker"},
		"u-priv": {ID: "u-priv", Name: "Corp registry", Hostname: "corp.kurra.test", UpstreamHost: "registry.corp.example", Ecosystem: "docker"},
	}}
	ctx := context.Background()

	cases := []struct {
		name string
		rec  catalog.Record
		want *artifactUpstream
	}{
		{"npm default", catalog.Record{Ecosystem: "npm"}, &artifactUpstream{Name: "npm Registry", Host: "registry.npmjs.org", WellKnown: true}},
		{"pypi", catalog.Record{Ecosystem: "pypi"}, &artifactUpstream{Name: "PyPI", Host: "pypi.org", WellKnown: true}},
		{"maven", catalog.Record{Ecosystem: "maven"}, &artifactUpstream{Name: "Maven Central", Host: "repo1.maven.org", WellKnown: true}},
		{"docker on docker hub", catalog.Record{Ecosystem: "docker", UpstreamID: "u-hub"}, &artifactUpstream{ID: "u-hub", Name: "Docker Hub", Host: "registry-1.docker.io", WellKnown: true}},
		{"docker custom", catalog.Record{Ecosystem: "docker", UpstreamID: "u-priv"}, &artifactUpstream{ID: "u-priv", Name: "Corp registry", Host: "registry.corp.example"}},
		{"deleted upstream row", catalog.Record{Ecosystem: "docker", UpstreamID: "gone"}, nil},
		{"no fixed upstream", catalog.Record{Ecosystem: "npm-published"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := newArtifactUpstreamResolver(Deps{Upstreams: store}, "t1").resolve(ctx, tc.rec)
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}

	t.Run("another tenant's upstream id resolves to nothing", func(t *testing.T) {
		got := newArtifactUpstreamResolver(Deps{Upstreams: store}, "t2").resolve(ctx, catalog.Record{Ecosystem: "docker", UpstreamID: "u-priv"})
		if got != nil {
			t.Fatalf("got %+v, want nil", got)
		}
	})
}

// A Docker mirror is a registry: its rows carry the registry id, and the
// upstream is the registry's own name and upstream URL.
func TestArtifactUpstreamResolver_DockerMirrorRegistry(t *testing.T) {
	regs := newFakeRegistryStore()
	reg, err := regs.Create(context.Background(), registries.Registry{
		TenantID: "t1", Ecosystem: registries.Docker, Kind: registries.KindMirror,
		Slug: "corp", DisplayName: "Corp registry", UpstreamURL: "https://registry.corp.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	deps := Deps{Registries: regs, Upstreams: scopedUpstreamStore{tenant: "t1"}}
	rec := catalog.Record{Ecosystem: "docker", UpstreamID: reg.ID}

	got := newArtifactUpstreamResolver(deps, "t1").resolve(context.Background(), rec)
	if got == nil || got.ID != reg.ID || got.Name != "Corp registry" || got.Host != "registry.corp.example" {
		t.Fatalf("got %+v", got)
	}
	if got := newArtifactUpstreamResolver(deps, "t2").resolve(context.Background(), rec); got != nil {
		t.Fatalf("another tenant resolved %+v", got)
	}
}

func TestLookupArtifactHandler_ReturnsUpstream(t *testing.T) {
	reader := &fakeCatalogReader{records: map[string]catalog.Record{
		"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": {Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz"},
	}}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/lookup?ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz", nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReadOnly})
	lookupArtifactHandler(Deps{Catalog: reader})(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d (body: %s)", w.Code, w.Body.String())
	}
	var raw struct {
		Upstream map[string]any `json:"upstream"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if raw.Upstream["name"] != "npm Registry" || raw.Upstream["host"] != "registry.npmjs.org" || raw.Upstream["well_known"] != true {
		t.Fatalf("unexpected upstream: %+v", raw.Upstream)
	}
	if _, has := raw.Upstream["id"]; has {
		t.Fatalf("a fixed upstream has no id: %+v", raw.Upstream)
	}
}
