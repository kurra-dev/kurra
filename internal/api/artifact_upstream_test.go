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
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestArtifactUpstreamResolver(t *testing.T) {
	ctx := context.Background()
	regs := newFakeRegistryStore()
	mirror := func(slug, name, upstreamURL string) registries.Registry {
		reg, err := regs.Create(ctx, registries.Registry{
			TenantID: "t1", Ecosystem: registries.Docker, Kind: registries.KindMirror,
			Slug: slug, DisplayName: name, UpstreamURL: upstreamURL,
		})
		if err != nil {
			t.Fatal(err)
		}
		return reg
	}
	hub := mirror("hub", "my hub mirror", "https://registry-1.docker.io")
	priv := mirror("corp", "Corp registry", "https://registry.corp.example")
	hosted, err := regs.Create(ctx, registries.Registry{
		TenantID: "t1", Ecosystem: registries.Docker, Kind: registries.KindHosted, Slug: "own", DisplayName: "Own",
	})
	if err != nil {
		t.Fatal(err)
	}
	pathMirror := func(eco ecosystem.Ecosystem, slug, name, upstreamURL string) registries.Registry {
		reg, err := regs.Create(ctx, registries.Registry{
			TenantID: "t1", Ecosystem: eco, Kind: registries.KindMirror,
			Slug: slug, DisplayName: name, UpstreamURL: upstreamURL,
		})
		if err != nil {
			t.Fatal(err)
		}
		return reg
	}
	npmPublic := pathMirror(registries.NPM, "npmjs", "npm mirror", "https://registry.npmjs.org")
	npmPrivate := pathMirror(registries.NPM, "internal", "Internal npm", "https://npm.corp.example")
	deps := Deps{Registries: regs}

	cases := []struct {
		name string
		rec  catalog.Record
		want *artifactUpstream
	}{
		{"npm mirror of the public registry", catalog.Record{Ecosystem: "npm", RegistryID: npmPublic.ID}, &artifactUpstream{ID: npmPublic.ID, Name: "npm Registry", Host: "registry.npmjs.org", WellKnown: true}},
		{"npm mirror of a private registry", catalog.Record{Ecosystem: "npm", RegistryID: npmPrivate.ID}, &artifactUpstream{ID: npmPrivate.ID, Name: "Internal npm", Host: "npm.corp.example"}},
		// Not the ecosystem's public registry: the row did not come from there.
		{"npm row naming no registry", catalog.Record{Ecosystem: "npm"}, nil},
		{"pypi row naming no registry", catalog.Record{Ecosystem: "pypi"}, nil},
		{"docker on docker hub", catalog.Record{Ecosystem: "docker", UpstreamID: hub.ID}, &artifactUpstream{ID: hub.ID, Name: "Docker Hub", Host: "registry-1.docker.io", WellKnown: true}},
		{"docker custom", catalog.Record{Ecosystem: "docker", UpstreamID: priv.ID}, &artifactUpstream{ID: priv.ID, Name: "Corp registry", Host: "registry.corp.example"}},
		{"deleted registry row", catalog.Record{Ecosystem: "docker", UpstreamID: "gone"}, nil},
		{"a hosted registry is no upstream", catalog.Record{Ecosystem: "docker", UpstreamID: hosted.ID}, nil},
		{"no fixed upstream", catalog.Record{Ecosystem: "npm-published"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := newArtifactUpstreamResolver(deps, "t1").resolve(ctx, tc.rec)
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}

	t.Run("another tenant's registry id resolves to nothing", func(t *testing.T) {
		got := newArtifactUpstreamResolver(deps, "t2").resolve(ctx, catalog.Record{Ecosystem: "docker", UpstreamID: priv.ID})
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
	deps := Deps{Registries: regs}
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
	regs := newFakeRegistryStore()
	reg, err := regs.Create(context.Background(), registries.Registry{
		TenantID: "t1", Ecosystem: registries.NPM, Kind: registries.KindMirror,
		Slug: "npmjs", DisplayName: "npm mirror", UpstreamURL: "https://registry.npmjs.org",
	})
	if err != nil {
		t.Fatal(err)
	}
	reader := &fakeCatalogReader{records: map[string]catalog.Record{
		"npm/left-pad/1.3.0/left-pad-1.3.0.tgz": {Ecosystem: "npm", Name: "left-pad", Version: "1.3.0", Path: "left-pad-1.3.0.tgz", RegistryID: reg.ID},
	}}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/tenants/t1/artifacts/lookup?ecosystem=npm&name=left-pad&version=1.3.0&path=left-pad-1.3.0.tgz", nil)
	c.Params = gin.Params{{Key: "tenant_id", Value: "t1"}}
	c.Set(principalContextKey, auth.Principal{TenantID: "t1", Role: tenancy.RoleReader})
	lookupArtifactHandler(Deps{Catalog: reader, Registries: regs})(c)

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
	if raw.Upstream["id"] != reg.ID {
		t.Fatalf("upstream id = %v, want the mirror's %s", raw.Upstream["id"], reg.ID)
	}
}
