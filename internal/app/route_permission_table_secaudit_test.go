package app

import (
	"context"
	"io"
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
	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// ownerOfEverything makes every user the owner of organization hwOrg.
type ownerOfEverything struct{ orgaccess.Store }

func (ownerOfEverything) GetMembership(_ context.Context, userID, orgID string) (orgaccess.Membership, error) {
	return orgaccess.Membership{UserID: userID, OrganizationID: orgID, Role: tenancy.OrgRoleOwner}, nil
}

// TestSecaudit_RoutePermissionTable derives, for every /api/v1 route of the
// open-source router plus the hosted ecosystems' admin routes, which single
// catalog key unlocks it: a token whose whole permission set is that one key
// is tried against the route, and a 403 means the key is not enough. A route
// that no key unlocks, or that every key does, is reported.
func TestSecaudit_RoutePermissionTable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	gin.DefaultErrorWriter = io.Discard

	store := rbactest.NewStore()
	principals := map[string]auth.Principal{}
	for _, p := range rbac.AllPermissions() {
		principals["kurra_"+string(p)] = auth.Principal{
			TenantID: hwTenant, OrganizationID: hwOrg, UserID: "u1", Role: tenancy.RoleAdmin, RoleID: "admin",
			TokenPermissions: map[string]struct{}{string(p): {}}, RegistryScope: auth.RegistryScopeAll,
		}
	}
	principals["kurra_none"] = auth.Principal{
		TenantID: hwTenant, OrganizationID: hwOrg, UserID: "u1", Role: tenancy.RoleAdmin, RoleID: "admin",
		TokenPermissions: map[string]struct{}{}, RegistryScope: auth.RegistryScopeAll,
	}

	var funcs []RouteFunc
	for _, r := range ecosystemRoutesUnderTest(t) {
		funcs = append(funcs, r.Func)
	}
	orgs := ownerOfEverything{}
	deps := api.Deps{
		Tokens:               authtest.NewTokenStore(principals),
		PermissionResolver:   api.NewPermissionResolver(store, nil, api.WithOrgMemberships(orgs)),
		Registries:           fakeRegistries{},
		OrgMemberships:       orgs,
		Entitlement:          entitlement.Static{},
		RateLimitTokens:      ratelimit.NewTokenBucket(),
		RateLimitConcurrency: ratelimit.NewConcurrencyLimiter(),

		RateLimitDefaultRPS: 1e6, RateLimitDefaultBurst: 1e6, RateLimitDefaultConcurrency: 1e6,
		ExtendRoutes: composeExtendRoutes(append(funcs, func(_ *gin.Engine, admin *gin.RouterGroup, d api.Deps) {
			api.RegisterBillingNotAvailable(admin, d)
		})...),
	}
	engine, ok := api.NewRouter(deps).(*gin.Engine)
	if !ok {
		t.Fatal("NewRouter did not return a *gin.Engine")
	}

	call := func(method, pattern, token string) int {
		path := hwFill(strings.ReplaceAll(pattern, "/:org_id", "/"+hwOrg), hwTenant, "r-a")
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec.Code
	}

	keys := rbac.AllPermissions()
	unlockedBy := map[string][]string{}
	var routes []string
	for _, r := range engine.Routes() {
		if !strings.HasPrefix(r.Path, "/api/v1/") && r.Path != "/api/v1" {
			continue
		}
		key := r.Method + " " + r.Path
		routes = append(routes, key)
		if call(r.Method, r.Path, "kurra_none") != http.StatusForbidden {
			unlockedBy[key] = []string{"(no key)"}
			continue
		}
		for _, p := range keys {
			if call(r.Method, r.Path, "kurra_"+string(p)) != http.StatusForbidden {
				unlockedBy[key] = append(unlockedBy[key], string(p))
			}
		}
	}
	sort.Strings(routes)

	used := map[string]bool{}
	for _, r := range routes {
		u := unlockedBy[r]
		for _, k := range u {
			used[k] = true
		}
		switch {
		case len(u) == 0:
			t.Logf("ROUTE-NO-KEY-UNLOCKS %s", r)
		case len(u) > 6:
			t.Logf("ROUTE-MANY %s <- %d keys", r, len(u))
		default:
			t.Logf("ROUTE %s <- %s", r, strings.Join(u, " | "))
		}
	}
	for _, p := range keys {
		if !used[string(p)] {
			t.Logf("KEY-UNUSED %s", p)
		}
	}
}
