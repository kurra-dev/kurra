package api

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// securityManager holds no pull permission, as it holds no oci:pull.
func asSecurityManager(p auth.Principal) auth.Principal {
	p.Role = tenancy.RoleSecurityManager
	p.RoleID = string(tenancy.RoleSecurityManager)
	return p
}

func TestCargoRead_NeedsPullPermission(t *testing.T) {
	env := newCargoRouterEnv(t)
	if rec := env.do(http.MethodGet, "/cargo/crates/3/f/foo"); rec.Code != http.StatusOK {
		t.Fatalf("publisher: status = %d, want 200", rec.Code)
	}
	hits := env.hits.Load()

	env.deps.Tokens = &fakeOCITokenStore{validToken: "kurra_test", principal: asSecurityManager(auth.Principal{TenantID: "t1", OrganizationID: "o1"})}
	if rec := env.do(http.MethodGet, "/cargo/crates/3/f/foo"); rec.Code != http.StatusForbidden {
		t.Fatalf("security_manager: status = %d, want 403", rec.Code)
	}
	if env.hits.Load() != hits {
		t.Fatal("a refused read reached the upstream")
	}
}

func TestNuGetRead_NeedsPullPermission(t *testing.T) {
	env := newNuGetMirrorEnv(t)
	if rec := env.get(nugetA + "/v3/index.json"); rec.Code != http.StatusOK {
		t.Fatalf("publisher: status = %d, want 200", rec.Code)
	}

	env.deps.Tokens = &fakeOCITokenStore{validToken: "kurra_test", principal: asSecurityManager(auth.Principal{TenantID: "t1", OrganizationID: "o1"})}
	env.router = nil
	if rec := env.get(nugetA + "/v3/index.json"); rec.Code != http.StatusForbidden {
		t.Fatalf("security_manager: status = %d, want 403", rec.Code)
	}
}

func TestRubyGemsRead_NeedsPullPermission(t *testing.T) {
	env := newRubyGemsMirrorEnv(t)
	if rec := env.get("/rubygems/mirror-a/versions"); rec.Code != http.StatusOK {
		t.Fatalf("publisher: status = %d, want 200", rec.Code)
	}

	env.deps.Tokens = &fakeOCITokenStore{validToken: "kurra_test", principal: asSecurityManager(auth.Principal{TenantID: "t1", OrganizationID: "o1"})}
	if rec := env.get("/rubygems/mirror-a/versions"); rec.Code != http.StatusForbidden {
		t.Fatalf("security_manager: status = %d, want 403", rec.Code)
	}
}

func TestTerraformHostRead_NeedsPullPermission(t *testing.T) {
	spy := &spyHosted{}
	deps := tfHostDeps(spy)
	deps.Tokens.(*fakeTokenStore).tokens["kurra_sm"] = asSecurityManager(auth.Principal{TenantID: tfHostTenant, OrganizationID: "org1", UserID: "u3"})
	h := NewTerraformHostHandler(deps)
	reg := tfHostedRegistry()

	for _, path := range []string{
		"/terraform/modules/v1/acme/vpc/aws/versions",
		"/terraform/modules/v1/acme/vpc/aws/1.2.3/download",
		"/terraform/providers/v1/acme/random/versions",
		"/terraform/providers/v1/acme/random/1.0.0/download/linux/amd64",
	} {
		rec := tfHostGet(h, &reg, http.MethodGet, path, "kurra_sm")
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", path, rec.Code)
		}
		if spy.last() != "" {
			t.Fatalf("%s: a refused request reached the hosted handler: %q", path, spy.last())
		}
	}
}

// Every path-addressed ecosystem refuses a role without its pull permission
// and serves one with it.
func TestPathEcosystemsRead_NeedPullPermission(t *testing.T) {
	ecosystems := []string{
		registries.NPM, registries.PyPI, registries.Maven, registries.NuGet, registries.Go,
		registries.Cargo, registries.RubyGems, registries.Composer, registries.Apt,
		registries.RPM, registries.Apk,
	}
	e := newResolutionEnv(t)
	engine := gin.New()
	tokens := newFakeTokenStore()
	tokens.tokens["tok-publisher"] = asMember(auth.Principal{TenantID: "t1", OrganizationID: "o1"})
	tokens.tokens["tok-sm"] = asSecurityManager(auth.Principal{TenantID: "t1", OrganizationID: "o1"})
	permissions := testPermissionResolver()
	for _, eco := range ecosystems {
		e.create(t, "t1", ecosystem.Ecosystem(eco), "main")
		g := engine.Group("/"+eco+"/:slug", withNpmAuth(tokens, permissions), ResolveRegistry(e.resolver, ecosystem.Ecosystem(eco), "slug"))
		g.GET("/*path", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	}
	for _, eco := range ecosystems {
		path := "/" + eco + "/main/x"
		if rec := e.request(engine, http.MethodGet, path, "tok-publisher"); rec.Code != http.StatusOK {
			t.Errorf("%s with the publisher role: status = %d, want 200", eco, rec.Code)
		}
		if rec := e.request(engine, http.MethodGet, path, "tok-sm"); rec.Code != http.StatusForbidden {
			t.Errorf("%s without a pull permission: status = %d, want 403", eco, rec.Code)
		}
	}
}
