package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// resolutionEnv mounts a fake ecosystem handler behind ResolveRegistry next to
// the real admin API, both sharing one store and one resolver.
type resolutionEnv struct {
	store    *fakeRegistryStore
	resolver *registries.Resolver
	admin    http.Handler
	eco      http.Handler
}

func newResolutionEnv(t *testing.T) *resolutionEnv {
	t.Helper()
	tokens := newFakeTokenStore()
	for _, role := range []tenancy.Role{tenancy.RoleAdmin, tenancy.RolePublisher, tenancy.RoleReader} {
		tokens.tokens["tok-"+string(role)] = auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: role, RoleID: string(role), UserID: "u-" + string(role)}
	}
	tokens.tokens["tok-admin-t2"] = auth.Principal{TenantID: "t2", OrganizationID: "o1", Role: tenancy.RoleAdmin, RoleID: string(tenancy.RoleAdmin), UserID: "u-t2"}
	rbacStore := rbactest.NewStore()
	role, err := rbacStore.CreateRole(t.Context(), "t1", "no-helm", "", rbactest.Keys(rbac.PermissionRegistriesRead))
	if err != nil {
		t.Fatal(err)
	}
	tokens.tokens["tok-no-helm"] = auth.Principal{TenantID: "t1", OrganizationID: "o1", Role: tenancy.RolePublisher, RoleID: role.ID, UserID: "u-no-helm"}
	store := newFakeRegistryStore()
	resolver := registries.NewResolver(store, registries.WithResolverTTL(time.Hour))
	permissions := NewPermissionResolver(rbacStore, nil)

	e := &resolutionEnv{store: store, resolver: resolver}
	e.admin = NewRouter(Deps{
		Tokens: tokens, PermissionResolver: permissions,
		Registries: store, RegistryInvalidator: resolver,
		Entitlement: entitlement.Static{},
		RegistryContent: func(context.Context, string) (storage.Store, error) {
			return memstore.New(), nil
		},
		RateLimitTokens: ratelimit.NewTokenBucket(), RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS: 1000, RateLimitDefaultBurst: 1000, RateLimitDefaultConcurrency: 100,
	})

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	handler := func(c *gin.Context) {
		reg := RegistryFrom(c)
		fromCtx, ok := registries.FromContext(c.Request.Context())
		if !ok || fromCtx.ID != reg.ID {
			c.String(http.StatusInternalServerError, "registry missing from request context")
			return
		}
		c.String(http.StatusOK, reg.ID)
	}
	npm := engine.Group("/npm/:slug", withNpmAuth(tokens, permissions), ResolveRegistry(resolver, ecosystem.NPM, "slug"))
	npm.GET("/*path", handler)
	npm.PUT("/*path", handler)
	helm := engine.Group("/helm/:reg", withNpmAuth(tokens, permissions), ResolveRegistry(resolver, ecosystem.Helm, "reg"))
	helm.GET("/*path", handler)
	// Docker is hostname-addressed, so it can never resolve by path.
	docker := engine.Group("/docker/:slug", withNpmAuth(tokens, permissions), ResolveRegistry(resolver, ecosystem.Docker, "slug"))
	docker.GET("/*path", handler)
	// Apt has a read permission and no write permission mapped.
	apt := engine.Group("/apt/:slug", withNpmAuth(tokens, permissions), ResolveRegistry(resolver, ecosystem.Apt, "slug"))
	apt.GET("/*path", handler)
	apt.PUT("/*path", handler)
	e.eco = engine
	return e
}

func (e *resolutionEnv) create(t *testing.T, tenant string, eco ecosystem.Ecosystem, slug string) registries.Registry {
	t.Helper()
	r, err := e.store.Create(t.Context(), registries.Registry{
		TenantID: tenant, Ecosystem: eco, Kind: registries.KindMirror, Slug: slug,
		DisplayName: slug, UpstreamURL: "https://u.example.com",
	})
	if err != nil {
		t.Fatalf("create %s/%s: %v", eco, slug, err)
	}
	return r
}

func (e *resolutionEnv) request(h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestResolveRegistry_ResolvesForPrincipalTenant(t *testing.T) {
	e := newResolutionEnv(t)
	r1 := e.create(t, "t1", ecosystem.NPM, "main")
	r2 := e.create(t, "t2", ecosystem.NPM, "main")

	rec := e.request(e.eco, http.MethodGet, "/npm/main/left-pad", "tok-admin")
	if rec.Code != http.StatusOK || rec.Body.String() != r1.ID {
		t.Fatalf("t1: %d %q, want %s", rec.Code, rec.Body.String(), r1.ID)
	}
	rec = e.request(e.eco, http.MethodGet, "/npm/main/left-pad", "tok-admin-t2")
	if rec.Code != http.StatusOK || rec.Body.String() != r2.ID {
		t.Fatalf("t2: %d %q, want %s (same slug, different tenant)", rec.Code, rec.Body.String(), r2.ID)
	}
}

func TestResolveRegistry_OtherTenantsRegistryIs404(t *testing.T) {
	e := newResolutionEnv(t)
	e.create(t, "t2", ecosystem.NPM, "private")

	rec := e.request(e.eco, http.MethodGet, "/npm/private/x", "tok-admin")
	assertRegistryNotFound(t, rec)
}

func assertRegistryNotFound(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code != CodeNotFound {
		t.Fatalf("body = %q, want a not_found error envelope", rec.Body.String())
	}
}

func TestResolveRegistry_UnknownSlug404(t *testing.T) {
	e := newResolutionEnv(t)
	assertRegistryNotFound(t, e.request(e.eco, http.MethodGet, "/npm/nope/x", "tok-admin"))
}

func TestResolveRegistry_WrongEcosystem404(t *testing.T) {
	e := newResolutionEnv(t)
	e.create(t, "t1", ecosystem.PyPI, "main")
	assertRegistryNotFound(t, e.request(e.eco, http.MethodGet, "/npm/main/x", "tok-admin"))
}

func TestResolveRegistry_HostnameAddressedNotReachableByPath(t *testing.T) {
	e := newResolutionEnv(t)
	e.create(t, "t1", ecosystem.Docker, "images")
	assertRegistryNotFound(t, e.request(e.eco, http.MethodGet, "/docker/images/x", "tok-admin"))
}

func TestResolveRegistry_Authz(t *testing.T) {
	e := newResolutionEnv(t)
	e.create(t, "t1", ecosystem.NPM, "main")
	e.create(t, "t1", ecosystem.Helm, "charts")

	cases := []struct {
		name, method, path, token string
		want                      int
	}{
		{"no token", http.MethodGet, "/npm/main/x", "", http.StatusUnauthorized},
		{"bad token", http.MethodGet, "/npm/main/x", "nope", http.StatusUnauthorized},
		{"npm read needs no extra permission", http.MethodGet, "/npm/main/x", "tok-reader", http.StatusOK},
		{"npm publish without permission", http.MethodPut, "/npm/main/x", "tok-reader", http.StatusForbidden},
		{"npm publish with permission", http.MethodPut, "/npm/main/x", "tok-publisher", http.StatusOK},
		{"helm read with permission", http.MethodGet, "/helm/charts/index.yaml", "tok-reader", http.StatusOK},
		{"helm read without permission", http.MethodGet, "/helm/charts/index.yaml", "tok-no-helm", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.request(e.eco, tc.method, tc.path, tc.token)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusForbidden {
				var env ErrorEnvelope
				if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code != CodeForbidden {
					t.Errorf("body = %q, want a forbidden error envelope", rec.Body.String())
				}
			}
		})
	}
}

func TestResolveRegistry_NoPrincipalIs401(t *testing.T) {
	engine := gin.New()
	engine.GET("/npm/:slug", ResolveRegistry(registries.NewResolver(newFakeRegistryStore()), ecosystem.NPM, "slug"), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/npm/main", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestResolveRegistry_RemovedRestoredThroughAdminAPI(t *testing.T) {
	e := newResolutionEnv(t)
	r := e.create(t, "t1", ecosystem.NPM, "main")
	adminPath := "/api/v1/tenants/t1/registries/" + r.ID

	// Warm the (one hour) cache.
	if rec := e.request(e.eco, http.MethodGet, "/npm/main/x", "tok-admin"); rec.Code != http.StatusOK {
		t.Fatalf("warm: %d", rec.Code)
	}

	if rec := e.request(e.admin, http.MethodDelete, adminPath, "tok-admin"); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	assertRegistryNotFound(t, e.request(e.eco, http.MethodGet, "/npm/main/x", "tok-admin"))

	if rec := e.request(e.admin, http.MethodPost, adminPath+"/restore", "tok-admin"); rec.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.request(e.eco, http.MethodGet, "/npm/main/x", "tok-admin"); rec.Code != http.StatusOK {
		t.Fatalf("after restore: %d %s", rec.Code, rec.Body.String())
	}

	// Purge needs the registry removed first; it must also drop the cache.
	e.request(e.admin, http.MethodDelete, adminPath, "tok-admin")
	if rec := e.request(e.admin, http.MethodPost, adminPath+"/purge", "tok-admin"); rec.Code != http.StatusOK {
		t.Fatalf("purge: %d %s", rec.Code, rec.Body.String())
	}
	assertRegistryNotFound(t, e.request(e.eco, http.MethodGet, "/npm/main/x", "tok-admin"))
}

func TestResolveRegistry_UpdateInvalidatesCache(t *testing.T) {
	e := newResolutionEnv(t)
	r := e.create(t, "t1", ecosystem.NPM, "main")
	e.request(e.eco, http.MethodGet, "/npm/main/x", "tok-admin")

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/tenants/t1/registries/"+r.ID, strings.NewReader(`{"display_name":"Renamed"}`))
	req.Header.Set("Authorization", "Bearer tok-admin")
	req.Header.Set("Content-Type", "application/json")
	e.admin.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	// The next resolution reads the store again rather than serving the old row.
	if e.resolver.Len() != 0 {
		t.Errorf("cache still holds %d entries after an update", e.resolver.Len())
	}
}

// A new ecosystem must come with a pull permission, or its reads would need
// nothing beyond a valid token and no token could be limited from them.
func TestEveryEcosystemHasAPullPermission(t *testing.T) {
	for _, eco := range ecosystem.All {
		if perm, _ := RegistryPermission(eco, http.MethodGet); perm == "" {
			t.Errorf("ecosystem %q has no pull permission", eco)
		}
	}
}

// Ecosystems with no write permission mapped. The list should shrink: an
// ecosystem leaves it when it gains a wire write route, and a new ecosystem
// must not join it.
var ecosystemsWithoutWritePermission = map[ecosystem.Ecosystem]string{
	// No wire write route exists today; uploads go through the admin API.
	ecosystem.Apt: "no wire write route",
	// No wire write route exists today; uploads go through the admin API.
	ecosystem.Apk: "no wire write route",
}

func TestRegistryPermissionMaps_CoverEveryEcosystem(t *testing.T) {
	for _, eco := range ecosystem.All {
		if _, ok := registryReadPermissions[eco]; !ok {
			t.Errorf("ecosystem %q has no entry in registryReadPermissions", eco)
		}
		_, hasWrite := registryWritePermissions[eco]
		_, exempt := ecosystemsWithoutWritePermission[eco]
		switch {
		case !registries.KindAllowed(eco, registries.KindHosted):
			// A mirror-only ecosystem has nothing to publish to.
			if hasWrite || exempt {
				t.Errorf("mirror-only ecosystem %q has a write permission or an exemption", eco)
			}
		case !hasWrite && !exempt:
			t.Errorf("ecosystem %q has no entry in registryWritePermissions and is not exempt", eco)
		case hasWrite && exempt:
			t.Errorf("ecosystem %q now has a write permission; remove it from the exemption list", eco)
		}
	}
	for eco := range ecosystemsWithoutWritePermission {
		if !isKnownEcosystem(eco) {
			t.Errorf("exempt ecosystem %q is not a known ecosystem", eco)
		}
	}
}

func TestRegistryPermissionMaps_KeysAreKnownEcosystems(t *testing.T) {
	for name, m := range map[string]map[ecosystem.Ecosystem]rbac.Permission{
		"registryReadPermissions":  registryReadPermissions,
		"registryWritePermissions": registryWritePermissions,
	} {
		for eco := range m {
			if !isKnownEcosystem(eco) {
				t.Errorf("%s has a key %q that is not a known ecosystem", name, eco)
			}
		}
	}
}

func TestRegistryPermissionMaps_ValuesAreRegistryScoped(t *testing.T) {
	scoped := map[rbac.Permission]bool{}
	for _, p := range rbac.RegistryScopedPermissions() {
		scoped[p] = true
	}
	for name, m := range map[string]map[ecosystem.Ecosystem]rbac.Permission{
		"registryReadPermissions":  registryReadPermissions,
		"registryWritePermissions": registryWritePermissions,
	} {
		for eco, p := range m {
			if !scoped[p] {
				t.Errorf("%s[%s] = %q, which is not in rbac.RegistryScopedPermissions()", name, eco, p)
			}
		}
	}
}

func isKnownEcosystem(eco ecosystem.Ecosystem) bool {
	return slices.Contains(registries.Ecosystems, eco)
}

// A write on an ecosystem with no write permission mapped is refused for
// every principal, an admin included; reads still resolve.
func TestResolveRegistry_UnmappedWriteIsDenied(t *testing.T) {
	e := newResolutionEnv(t)
	e.create(t, "t1", ecosystem.Apt, "main")

	if _, exempt := ecosystemsWithoutWritePermission[ecosystem.Apt]; !exempt {
		t.Fatal("apt is expected to have no write permission")
	}
	rec := e.request(e.eco, http.MethodPut, "/apt/main/pool/x.deb", "tok-admin")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("apt PUT: status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code != CodeForbidden {
		t.Fatalf("apt PUT: body = %q, want a forbidden error envelope", rec.Body.String())
	}
	if rec := e.request(e.eco, http.MethodGet, "/apt/main/dists/x", "tok-admin"); rec.Code != http.StatusOK {
		t.Fatalf("apt GET: status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

func TestRegistryPermission(t *testing.T) {
	cases := []struct {
		eco    ecosystem.Ecosystem
		method string
		want   string // "" means no permission is needed; deniedWrite means refused
	}{
		{ecosystem.Docker, http.MethodGet, string(rbac.PermissionOCIPull)},
		{ecosystem.Docker, http.MethodPut, string(rbac.PermissionOCIPublish)},
		{ecosystem.Helm, http.MethodHead, string(rbac.PermissionHelmPull)},
		{ecosystem.Helm, http.MethodPost, string(rbac.PermissionHelmPublish)},
		{ecosystem.NPM, http.MethodGet, string(rbac.PermissionNPMPull)},
		{ecosystem.NPM, http.MethodPut, string(rbac.PermissionNPMPublish)},
		{ecosystem.PyPI, http.MethodGet, string(rbac.PermissionPyPIPull)},
		{ecosystem.Maven, http.MethodHead, string(rbac.PermissionMavenPull)},
		{ecosystem.NuGet, http.MethodGet, string(rbac.PermissionNuGetPull)},
		{ecosystem.Go, http.MethodGet, string(rbac.PermissionGoPull)},
		{ecosystem.Cargo, http.MethodGet, string(rbac.PermissionCargoPull)},
		{ecosystem.RubyGems, http.MethodGet, string(rbac.PermissionRubyGemsPull)},
		{ecosystem.Composer, http.MethodGet, string(rbac.PermissionComposerPull)},
		{ecosystem.Terraform, http.MethodGet, string(rbac.PermissionTerraformPull)},
		{ecosystem.Apt, http.MethodGet, string(rbac.PermissionAptPull)},
		{ecosystem.Apt, http.MethodPut, deniedWrite},
		{ecosystem.Apt, http.MethodDelete, deniedWrite},
		{ecosystem.Apk, http.MethodPost, deniedWrite},
		{ecosystem.RPM, http.MethodGet, string(rbac.PermissionRPMPull)},
		{ecosystem.Apk, http.MethodGet, string(rbac.PermissionApkPull)},
		{ecosystem.Homebrew, http.MethodGet, string(rbac.PermissionHomebrewPull)},
		{ecosystem.Homebrew, http.MethodPut, deniedWrite},
		// A read no permission is mapped for is refused, not left to any
		// valid token.
		{"unknown", http.MethodGet, deniedWrite},
		{"unknown", http.MethodPut, deniedWrite},
	}
	for _, tc := range cases {
		perm, ok := RegistryPermission(tc.eco, tc.method)
		got := string(perm)
		if !ok {
			got = deniedWrite
		}
		if got != tc.want {
			t.Errorf("RegistryPermission(%s, %s) = %q, ok=%v, want %q", tc.eco, tc.method, perm, ok, tc.want)
		}
	}
}

const deniedWrite = "denied"
