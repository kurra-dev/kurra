package api

import (
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// newCrossTenantWalkEnv is the route walk's router with a principal holding
// every tenant permission and the owner role of its own organization.
func newCrossTenantWalkEnv(t *testing.T) *routeWalkEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	rbacStore := rbactest.NewStore()
	principal := auth.Principal{
		TenantID: walkTenant, OrganizationID: walkOrg, UserID: "u-walk",
		Role: tenancy.RoleAdmin, RoleID: "admin",
	}
	orgs := newFakeOrgMemberships()
	orgs.m["u-walk/"+walkOrg] = tenancy.OrgRoleOwner
	permissions := NewPermissionResolver(rbacStore, nil, WithOrgMemberships(orgs))

	tokens := newFakeTokenStore()
	tokens.tokens[walkToken] = principal

	deps := routeWalkDeps(t, tokens, permissions, newFakeRegistryStore())
	deps.OrgMemberships = orgs
	engine, ok := NewRouter(deps).(*gin.Engine)
	if !ok {
		t.Fatal("NewRouter did not return a *gin.Engine")
	}
	return &routeWalkEnv{engine: engine}
}

func fillCross(pattern, tenant, org string) string {
	segs := strings.Split(pattern, "/")
	for i, s := range segs {
		switch {
		case s == ":tenant_id":
			segs[i] = tenant
		case s == ":org_id":
			segs[i] = org
		case strings.HasPrefix(s, ":"):
			segs[i] = "x-" + strings.TrimPrefix(s, ":")
		case strings.HasPrefix(s, "*"):
			segs[i] = "x"
		}
	}
	return strings.Join(segs, "/")
}

// crossTenantSelfScoped are the routes whose path names a tenant or an
// organization the caller does not hold a role in on purpose: they act as the
// signed-in person's own identity and decide inside the handler (a browser
// session, and the person's own account there).
var crossTenantSelfScoped = map[string]string{
	"POST /api/v1/tenants/:tenant_id/sessions":       "refuses a bearer token; a session needs an account of the caller's own email in the tenant",
	"GET /api/v1/organizations/:org_id/tenants/mine": "lists the caller's own tenants; another organization needs a GitHub-verified email and a session lineage no bearer has",
}

// TestSecaudit_AdminRoutesRefuseAnotherTenantOrOrg walks every /api/v1 route
// that names a tenant or organization in its path with a fully privileged
// principal of tenant t1/org o1 addressing tenant t-other or org o-other, and
// lists every route that answers anything but 403/404.
func TestSecaudit_AdminRoutesRefuseAnotherTenantOrOrg(t *testing.T) {
	env := newCrossTenantWalkEnv(t)

	// Premise: the same principal is not refused on its own tenant.
	if rec := env.call(http.MethodGet, "/api/v1/tenants/"+walkTenant+"/users", "Bearer "+walkToken); rec.Code == http.StatusForbidden {
		t.Fatalf("premise: own-tenant users list answered 403: %s", rec.Body.String())
	}

	var leaks []string
	for _, r := range env.engine.Routes() {
		if !strings.HasPrefix(r.Path, "/api/v1") {
			continue
		}
		hasTenant := strings.Contains(r.Path, ":tenant_id")
		hasOrg := strings.Contains(r.Path, ":org_id")
		if !hasTenant && !hasOrg {
			continue
		}
		type probe struct{ name, tenant, org string }
		var probes []probe
		if hasTenant && !hasOrg {
			probes = append(probes, probe{"other-tenant", "t-other", walkOrg})
		}
		if hasOrg {
			probes = append(probes, probe{"other-org", walkTenant, "o-other"})
		}
		for _, p := range probes {
			rec := env.call(r.Method, fillCross(r.Path, p.tenant, p.org), "Bearer "+walkToken)
			if _, selfScoped := crossTenantSelfScoped[routeKey(r)]; selfScoped {
				continue
			}
			if rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
				leaks = append(leaks, p.name+" "+routeKey(r)+" -> "+http.StatusText(rec.Code)+" "+strings.TrimSpace(rec.Body.String()))
			}
		}
	}
	sort.Strings(leaks)
	for _, l := range leaks {
		t.Error(l)
	}
}
