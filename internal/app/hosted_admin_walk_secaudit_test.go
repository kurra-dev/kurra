package app

import (
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/api"
	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/auth/authtest"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	hwTenant = "t1"
	hwOrg    = "o1"
)

// hostedAdminWalk builds the real router with every hosted ecosystem's admin
// routes and three tokens: an admin of t1 holding every tenant permission, a
// member of t1 holding none, and an admin token limited to registry r-a.
func hostedAdminWalk(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	store := rbactest.NewStore()
	empty, err := store.CreateRole(t.Context(), hwTenant, "no-permissions", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	allRegistry := map[string]struct{}{}
	for _, p := range rbac.RegistryScopedPermissions() {
		allRegistry[string(p)] = struct{}{}
	}
	tokens := authtest.NewTokenStore(map[string]auth.Principal{
		"kurra_admin": {TenantID: hwTenant, OrganizationID: hwOrg, UserID: "u1", Role: tenancy.RoleAdmin, RoleID: "admin"},
		"kurra_empty": {TenantID: hwTenant, OrganizationID: hwOrg, UserID: "u2", Role: tenancy.RolePublisher, RoleID: empty.ID},
		"kurra_scoped": {
			TenantID: hwTenant, OrganizationID: hwOrg, UserID: "u1", Role: tenancy.RoleAdmin, RoleID: "admin", OwnerRoleID: "admin",
			TokenPermissions: allRegistry, RegistryScope: auth.RegistryScopeSelected,
			RegistryIDs: map[string]struct{}{"r-a": {}},
		},
	})

	var funcs []RouteFunc
	for _, r := range ecosystemRoutesUnderTest(t) {
		funcs = append(funcs, r.Func)
	}
	deps := api.Deps{
		Tokens:               tokens,
		PermissionResolver:   api.NewPermissionResolver(store, nil),
		Registries:           fakeRegistries{},
		Entitlement:          entitlement.Static{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),

		RateLimitDefaultRPS: 1000, RateLimitDefaultBurst: 1000, RateLimitDefaultConcurrency: 100,
		ExtendRoutes: composeExtendRoutes(funcs...),
	}
	engine, ok := api.NewRouter(deps).(*gin.Engine)
	if !ok {
		t.Fatal("NewRouter did not return a *gin.Engine")
	}
	return engine
}

func hwFill(pattern, tenant, registry string) string {
	segs := strings.Split(pattern, "/")
	for i, s := range segs {
		switch {
		case s == ":tenant_id":
			segs[i] = tenant
		case s == ":registry_id":
			segs[i] = registry
		case strings.HasPrefix(s, ":"):
			segs[i] = "x-" + strings.TrimPrefix(s, ":")
		case strings.HasPrefix(s, "*"):
			segs[i] = "x"
		}
	}
	return strings.Join(segs, "/")
}

func hwCall(e *gin.Engine, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

// TestSecaudit_HostedAdminRoutes walks every admin route the hosted
// ecosystems add and reports the ones that do not answer 403 to a member
// holding no permission, that answer anything but 403/404 to an admin of
// another tenant, or that a token limited to registry r-a can use on r-b.
func TestSecaudit_HostedAdminRoutes(t *testing.T) {
	e := hostedAdminWalk(t)
	walked := 0
	var bad []string
	for _, r := range e.Routes() {
		if !strings.HasPrefix(r.Path, "/api/v1/tenants/:tenant_id/registries/:registry_id/") ||
			!hostedRouteSegment(r.Path) {
			continue
		}
		walked++
		key := r.Method + " " + r.Path

		// These look the registry up in the caller's own tenant first and check
		// the permission in the handler, so that a refusal is audited with the
		// registry it named; the fake store has none, so they answer 404/500
		// here. Their checks were read, not walked.
		if _, inHandler := inHandlerPermission[key]; !inHandler {
			if rec := hwCall(e, r.Method, hwFill(r.Path, hwTenant, "r-a"), "kurra_empty"); rec.Code != http.StatusForbidden {
				bad = append(bad, "no-permission "+key+" -> "+http.StatusText(rec.Code)+" "+strings.TrimSpace(rec.Body.String()))
			}
		}
		if rec := hwCall(e, r.Method, hwFill(r.Path, "t-other", "r-a"), "kurra_admin"); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
			bad = append(bad, "other-tenant "+key+" -> "+http.StatusText(rec.Code)+" "+strings.TrimSpace(rec.Body.String()))
		}
		if rec := hwCall(e, r.Method, hwFill(r.Path, hwTenant, "r-b"), "kurra_scoped"); rec.Code != http.StatusForbidden {
			bad = append(bad, "other-registry "+key+" -> "+http.StatusText(rec.Code)+" "+strings.TrimSpace(rec.Body.String()))
		}
	}
	if walked < 40 {
		t.Fatalf("walked only %d hosted admin routes", walked)
	}
	t.Logf("walked %d hosted admin routes", walked)
	sort.Strings(bad)
	for _, b := range bad {
		t.Error(b)
	}
}

// inHandlerPermission are the hosted admin routes whose permission check runs
// inside the handler, after a lookup of the registry in the caller's tenant.
var inHandlerPermission = map[string]struct{}{
	"DELETE /api/v1/tenants/:tenant_id/registries/:registry_id/composer-packages/:vendor/:name/abandoned":           {},
	"PUT /api/v1/tenants/:tenant_id/registries/:registry_id/composer-packages/:vendor/:name/abandoned":              {},
	"POST /api/v1/tenants/:tenant_id/registries/:registry_id/composer-packages":                                     {},
	"POST /api/v1/tenants/:tenant_id/registries/:registry_id/go-modules":                                            {},
	"DELETE /api/v1/tenants/:tenant_id/registries/:registry_id/maven-packages/:group_id/:artifact_id/:version":      {},
	"POST /api/v1/tenants/:tenant_id/registries/:registry_id/maven-packages/:group_id/:artifact_id/:version_action": {},
	"DELETE /api/v1/tenants/:tenant_id/registries/:registry_id/nuget-packages/:id/versions/:version/deprecation":    {},
	"PUT /api/v1/tenants/:tenant_id/registries/:registry_id/nuget-packages/:id/versions/:version/deprecation":       {},
	"POST /api/v1/tenants/:tenant_id/registries/:registry_id/terraform-modules":                                     {},
	"POST /api/v1/tenants/:tenant_id/registries/:registry_id/terraform-providers":                                   {},
}

// hostedRouteSegment reports whether path is one a hosted ecosystem adds
// beyond the core router's registry routes.
func hostedRouteSegment(path string) bool {
	rest := strings.TrimPrefix(path, "/api/v1/tenants/:tenant_id/registries/:registry_id/")
	for _, core := range []string{"restore", "purge", "cache/", "reservations", "signing-keys", "npm/", "tombstones"} {
		if strings.HasPrefix(rest, core) {
			return false
		}
	}
	return true
}
