package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// limitedTo is a token owned by a publisher that holds perms on only the
// registries with ids.
func limitedTo(perms []rbac.Permission, ids ...string) auth.Principal {
	return auth.Principal{
		TenantID: "t1", OrganizationID: "o1", UserID: "u1",
		Role: tenancy.RolePublisher, RoleID: string(tenancy.RolePublisher), OwnerRoleID: string(tenancy.RolePublisher),
		TokenID: "tok-1", TokenPermissions: keys(perms...),
		RegistryScope: auth.RegistryScopeSelected, RegistryIDs: idSet(ids...),
	}
}

func TestMayUseRegistry(t *testing.T) {
	cases := []struct {
		name string
		p    auth.Principal
		want bool
	}{
		{"a session has no scope", auth.Principal{}, true},
		{"all registries", auth.Principal{RegistryScope: auth.RegistryScopeAll}, true},
		{"a chosen registry", limitedTo(nil, "r1"), true},
		{"another registry", limitedTo(nil, "r2"), false},
		{"chosen with none chosen", limitedTo(nil), false},
		{"an unknown scope fails closed", auth.Principal{RegistryScope: "some"}, false},
	}
	for _, tc := range cases {
		if got := mayUseRegistry(tc.p, "r1"); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A token limited to chosen registries holds no tenant-wide permission, even
// when its subset and its owner both include one.
func TestRegistryLimitedToken_DropsTenantWidePermissions(t *testing.T) {
	p := limitedTo([]rbac.Permission{rbac.PermissionNPMPull, rbac.PermissionTokensWrite, rbac.PermissionUsersWrite, rbac.PermissionRegistriesAdmin}, "r1")
	p.OwnerRoleID = string(tenancy.RoleAdmin)
	resolvePrincipalPermissions(t.Context(), testPermissionResolver(), &p)
	if len(p.Permissions) != 1 {
		t.Fatalf("permissions = %v, want only %s", p.Permissions, rbac.PermissionNPMPull)
	}
	if _, ok := p.Permissions[string(rbac.PermissionNPMPull)]; !ok {
		t.Fatalf("permissions = %v, want %s", p.Permissions, rbac.PermissionNPMPull)
	}
}

// A delete permission acts on one registry, so a registry-limited token keeps
// it.
func TestRegistryLimitedToken_KeepsDeletePermissions(t *testing.T) {
	p := limitedTo([]rbac.Permission{rbac.PermissionCargoDelete, rbac.PermissionOCIDelete, rbac.PermissionRegistriesAdmin}, "r1")
	p.OwnerRoleID = string(tenancy.RoleAdmin)
	resolvePrincipalPermissions(t.Context(), testPermissionResolver(), &p)
	if len(p.Permissions) != 2 {
		t.Fatalf("permissions = %v, want %s and %s", p.Permissions, rbac.PermissionCargoDelete, rbac.PermissionOCIDelete)
	}
	for _, k := range []rbac.Permission{rbac.PermissionCargoDelete, rbac.PermissionOCIDelete} {
		if _, ok := p.Permissions[string(k)]; !ok {
			t.Fatalf("permissions = %v, want %s", p.Permissions, k)
		}
	}
}

func TestEveryRegistryScopedPermissionExists(t *testing.T) {
	all := keys()
	for _, p := range rbac.AllPermissions() {
		all[string(p)] = struct{}{}
	}
	for _, p := range rbac.RegistryScopedPermissions() {
		if _, ok := all[string(p)]; !ok {
			t.Errorf("registry-scoped permission %q is not in the catalog", p)
		}
	}
}

// The catalogue tells the console which permissions a registry-limited token
// may hold, so the client keeps no list of its own.
func TestListPermissions_FlagsRegistryScoped(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/permissions", nil)
	listPermissionsHandler(Deps{RBAC: rbactest.NewStore()})(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body struct {
		Data []rbac.PermissionInfo `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	flag := map[string]bool{}
	for _, p := range body.Data {
		flag[p.Key] = p.RegistryScoped
	}
	for key, want := range map[rbac.Permission]bool{
		rbac.PermissionNPMPull: true, rbac.PermissionOCIPublish: true, rbac.PermissionTerraformPull: true,
		rbac.PermissionTokensWrite: false, rbac.PermissionRegistriesAdmin: false,
	} {
		if got, ok := flag[string(key)]; !ok || got != want {
			t.Errorf("registry_scoped for %s = %v (present %v), want %v", key, got, ok, want)
		}
	}

	var raw struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	got := map[string][2]any{}
	for _, p := range raw.Data {
		got[p["key"].(string)] = [2]any{p["verb_class"], p["scope"]}
	}
	for key, want := range map[rbac.Permission][2]any{
		rbac.PermissionNPMPull:         {"pull", "registry"},
		rbac.PermissionNPMDelete:       {"delete", "registry"},
		rbac.PermissionOCIDelete:       {"delete", "registry"},
		rbac.PermissionTokensWrite:     {"write", "tenant"},
		rbac.PermissionRegistriesAdmin: {"admin", "tenant"},
		rbac.PermissionSessionsRevoke:  {"action", "tenant"},
		rbac.PermissionOrgSettingsRead: {"read", "org"},
	} {
		if got[string(key)] != want {
			t.Errorf("%s verb_class/scope = %v, want %v", key, got[string(key)], want)
		}
	}
}

func TestRegistryLimitedToken_PathRoutes(t *testing.T) {
	e := newResolutionEnv(t)
	a := e.create(t, "t1", registries.NPM, "a")
	b := e.create(t, "t1", registries.NPM, "b")
	tokens := newFakeTokenStore()
	tokens.tokens["tok-a"] = limitedTo([]rbac.Permission{rbac.PermissionNPMPull}, a.ID)
	engine := gin.New()
	g := engine.Group("/npm/:slug", withNpmAuth(tokens, testPermissionResolver()), ResolveRegistry(e.resolver, registries.NPM, "slug"))
	g.GET("/*path", func(c *gin.Context) { c.String(http.StatusOK, RegistryFrom(c).ID) })

	if rec := e.request(engine, http.MethodGet, "/npm/a/x", "tok-a"); rec.Code != http.StatusOK || rec.Body.String() != a.ID {
		t.Fatalf("the chosen registry: status = %d body %q, want 200", rec.Code, rec.Body)
	}
	if rec := e.request(engine, http.MethodGet, "/npm/b/x", "tok-a"); rec.Code != http.StatusForbidden {
		t.Fatalf("a registry it was not given (%s): status = %d, want 403", b.ID, rec.Code)
	}
}

func TestRegistryLimitedToken_TerraformHost(t *testing.T) {
	spy := &spyHosted{}
	deps := tfHostDeps(spy)
	reg := tfHostedRegistry()
	store := deps.Tokens.(*fakeTokenStore)
	store.tokens["kurra_here"] = limitedTo([]rbac.Permission{rbac.PermissionTerraformPull}, reg.ID)
	store.tokens["kurra_there"] = limitedTo([]rbac.Permission{rbac.PermissionTerraformPull}, "some-other-registry")
	for _, tok := range []string{"kurra_here", "kurra_there"} {
		p := store.tokens[tok]
		p.TenantID = tfHostTenant
		store.tokens[tok] = p
	}
	h := NewTerraformHostHandler(deps)
	path := "/terraform/modules/v1/acme/vpc/aws/versions"

	if rec := tfHostGet(h, &reg, http.MethodGet, path, "kurra_here"); rec.Code != http.StatusOK {
		t.Fatalf("the chosen registry: status = %d (%s), want 200", rec.Code, rec.Body)
	}
	spy.mu.Lock()
	spy.calls = nil
	spy.mu.Unlock()
	if rec := tfHostGet(h, &reg, http.MethodGet, path, "kurra_there"); rec.Code != http.StatusForbidden {
		t.Fatalf("another registry: status = %d, want 403", rec.Code)
	}
	if spy.last() != "" {
		t.Fatalf("a refused request reached the hosted handler: %q", spy.last())
	}
}

func TestRegistryLimitedToken_OCIHost(t *testing.T) {
	deps, _, _ := newOCITestDeps(t)
	reg := ociMirrorRegistry()
	for name, tc := range map[string]struct {
		ids  []string
		want int
	}{
		"the chosen registry": {[]string{reg.ID}, http.StatusOK},
		"another registry":    {[]string{"some-other-registry"}, http.StatusForbidden},
		"no registry at all":  {nil, http.StatusForbidden},
	} {
		p := limitedTo([]rbac.Permission{rbac.PermissionOCIPull}, tc.ids...)
		deps.Tokens = &fakeOCITokenStore{validToken: "kurra_test", principal: p}
		for _, path := range []string{"/v2/", "/v2/token"} {
			if rec := serveOCIHost(deps, reg, ociGet(path, "kurra_test")); rec.Code != tc.want {
				t.Errorf("%s: %s = %d, want %d", name, path, rec.Code, tc.want)
			}
		}
	}
}

func TestRegistryScopeGuard_AdminRoutes(t *testing.T) {
	engine := gin.New()
	var principal auth.Principal
	engine.Use(func(c *gin.Context) { c.Set(principalContextKey, principal) }, registryScopeGuard)
	reached := false
	engine.GET("/tenants/:tenant_id/registries/:registry_id/x", func(c *gin.Context) { reached = true; c.Status(http.StatusOK) })
	engine.GET("/tenants/:tenant_id/tokens", func(c *gin.Context) { c.Status(http.StatusOK) })

	do := func(path string) int {
		reached = false
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code
	}

	principal = limitedTo(nil, "r1")
	if code := do("/tenants/t1/registries/r1/x"); code != http.StatusOK || !reached {
		t.Fatalf("a chosen registry: status = %d", code)
	}
	if code := do("/tenants/t1/registries/r2/x"); code != http.StatusForbidden || reached {
		t.Fatalf("another registry: status = %d reached = %v, want 403 and not reached", code, reached)
	}
	if code := do("/tenants/t1/tokens"); code != http.StatusOK {
		t.Fatalf("a route naming no registry: status = %d, want 200", code)
	}
	principal = auth.Principal{}
	if code := do("/tenants/t1/registries/r2/x"); code != http.StatusOK {
		t.Fatalf("an unscoped principal: status = %d, want 200", code)
	}
}
