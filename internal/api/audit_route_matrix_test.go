package api

import (
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// matrixEnv is the route-walk router with one token per catalog permission,
// each resolving to a role that holds exactly that permission, plus an
// all-permission token and a registry-scoped one.
type matrixEnv struct {
	engine *gin.Engine
}

const (
	matrixAllToken    = "kurra_matrix_all"
	matrixScopedToken = "kurra_matrix_scoped"
	matrixScopedReg   = "reg-allowed"
)

func matrixTokenFor(p rbac.Permission) string { return "kurra_matrix_" + string(p) }

func newMatrixEnv(t *testing.T) *matrixEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	rbacStore := rbactest.NewStore()
	tokens := newFakeTokenStore()
	// Org-scoped keys come only from an organization role, never a tenant
	// role, so the matrix covers the tenant-scoped catalog.
	all := slices.DeleteFunc(rbac.AllPermissions(), func(p rbac.Permission) bool { return rbac.IsOrgScoped(string(p)) })
	keys := make([]string, 0, len(all))
	for _, p := range all {
		keys = append(keys, string(p))
		role, err := rbacStore.CreateRole(t.Context(), walkTenant, "only-"+string(p), "", []string{string(p)})
		if err != nil {
			t.Fatalf("create role for %s: %v", p, err)
		}
		tokens.tokens[matrixTokenFor(p)] = auth.Principal{
			TenantID: walkTenant, OrganizationID: walkOrg, UserID: "u-" + string(p),
			Role: tenancy.RolePublisher, RoleID: role.ID,
		}
	}
	allRole, err := rbacStore.CreateRole(t.Context(), walkTenant, "everything", "", keys)
	if err != nil {
		t.Fatalf("create all-permission role: %v", err)
	}
	tokens.tokens[matrixAllToken] = auth.Principal{
		TenantID: walkTenant, OrganizationID: walkOrg, UserID: "u-all",
		Role: tenancy.RoleAdmin, RoleID: allRole.ID,
	}
	tokens.tokens[matrixScopedToken] = auth.Principal{
		TenantID: walkTenant, OrganizationID: walkOrg, UserID: "u-scoped",
		Role: tenancy.RoleAdmin, RoleID: allRole.ID,
		RegistryScope: auth.RegistryScopeSelected,
		RegistryIDs:   map[string]struct{}{matrixScopedReg: {}},
	}

	permissions := NewPermissionResolver(rbacStore, nil)
	deps := routeWalkDeps(t, tokens, permissions, newFakeRegistryStore())
	deps.RateLimitDefaultRPS, deps.RateLimitDefaultBurst = 1e9, 1e9
	engine, ok := NewRouter(deps).(*gin.Engine)
	if !ok {
		t.Fatal("NewRouter did not return a *gin.Engine")
	}
	return &matrixEnv{engine: engine}
}

func (e *matrixEnv) call(method, path, token string) (int, string) {
	rec := (&routeWalkEnv{engine: e.engine}).call(method, path, "Bearer "+token)
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

// deniedForPermission reports a refusal for lack of a permission, or of the
// browser session a route requires of any bearer token.
func deniedForPermission(code int, body string) bool {
	return code == http.StatusForbidden &&
		(strings.Contains(body, "insufficient permission") || strings.Contains(body, "requires a browser session"))
}

func isMutating(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

// TestAuditMatrix_SingleKeyUnlocks records, for every /api/v1 route, which
// single catalog permission gets it past its permission check, and fails on
// a mutating route that a read/pull-class key unlocks.
func TestAuditMatrix_SingleKeyUnlocks(t *testing.T) {
	env := newMatrixEnv(t)
	classOf := map[string]string{}
	for _, e := range rbac.Catalog() {
		classOf[string(e.Key)] = string(e.Class)
	}
	var lines []string
	for _, r := range env.engine.Routes() {
		if !strings.HasPrefix(r.Path, "/api/v1") {
			continue
		}
		if _, open := adminRoutesWithoutPermission[routeKey(r)]; open {
			continue
		}
		path := fillParams(r.Path, "", "x")
		var unlock []string
		for _, p := range rbac.AllPermissions() {
			if rbac.IsOrgScoped(string(p)) {
				continue
			}
			code, body := env.call(r.Method, path, matrixTokenFor(p))
			if !deniedForPermission(code, body) {
				unlock = append(unlock, string(p))
			}
		}
		sort.Strings(unlock)
		lines = append(lines, fmt.Sprintf("%s\t%s", routeKey(r), strings.Join(unlock, ",")))
		if isMutating(r.Method) {
			for _, k := range unlock {
				if c := classOf[k]; c == "read" || c == "pull" {
					t.Errorf("%s is unlocked by %s (verb class %s)", routeKey(r), k, c)
				}
			}
		}
		if len(unlock) == 0 {
			t.Logf("%s: no single permission unlocks it", routeKey(r))
		}
	}
	sort.Strings(lines)
	t.Logf("route -> unlocking keys\n%s", strings.Join(lines, "\n"))
}

// TestAuditMatrix_CrossTenantAndOrg calls every tenant- or org-addressed
// route as an all-permission principal of tenant t1 / org o1 but names
// another tenant and org; nothing may answer other than 403 or 404.
func TestAuditMatrix_CrossTenantAndOrg(t *testing.T) {
	env := newMatrixEnv(t)
	for _, r := range env.engine.Routes() {
		if !strings.Contains(r.Path, ":tenant_id") && !strings.Contains(r.Path, ":org_id") {
			continue
		}
		switch routeKey(r) {
		case "GET /api/v1/organizations/:org_id/tenants/mine", "POST /api/v1/tenants/:tenant_id/sessions":
			// Cross-org by design: matched by the caller's verified email,
			// and tenant switching refuses a bearer token outright.
			continue
		}
		path := fillParams(r.Path, "", "x")
		path = strings.ReplaceAll(path, "/"+walkTenant, "/t-other")
		path = strings.ReplaceAll(path, "/"+walkOrg, "/o-other")
		code, body := env.call(r.Method, path, matrixAllToken)
		if code != http.StatusForbidden && code != http.StatusNotFound {
			t.Errorf("%s naming another tenant/org answered %d: %.200s", routeKey(r), code, body)
		}
	}
}

// TestAuditMatrix_RegistryScope calls every :registry_id route as an
// all-permission token scoped to one registry, naming a different one.
func TestAuditMatrix_RegistryScope(t *testing.T) {
	env := newMatrixEnv(t)
	var noRegistryParam []string
	for _, r := range env.engine.Routes() {
		if !strings.HasPrefix(r.Path, "/api/v1") {
			continue
		}
		path := fillParams(r.Path, "", "x")
		if strings.Contains(r.Path, ":registry_id") {
			path = strings.ReplaceAll(path, "x-registry_id", "reg-other")
			code, body := env.call(r.Method, path, matrixScopedToken)
			if code != http.StatusForbidden && code != http.StatusNotFound {
				t.Errorf("%s for an out-of-scope registry answered %d: %.200s", routeKey(r), code, body)
			}
			continue
		}
		code, body := env.call(r.Method, path, matrixScopedToken)
		if !deniedForPermission(code, body) && code != http.StatusNotFound && code != http.StatusUnauthorized {
			noRegistryParam = append(noRegistryParam, fmt.Sprintf("%s\t%d", routeKey(r), code))
		}
	}
	slices.Sort(noRegistryParam)
	t.Logf("routes without :registry_id that a registry-scoped all-permission token gets past auth on:\n%s", strings.Join(noRegistryParam, "\n"))
}
