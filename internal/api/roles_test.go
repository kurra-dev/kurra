package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func newRolesRouter(t *testing.T, store rbac.Store, tenantID string, role tenancy.Role) http.Handler {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tokens := newFakeTokenStore()
	tokens.tokens["tok"] = auth.Principal{
		TenantID: tenantID, OrganizationID: "org1", UserID: "u1", TokenID: "id1",
		Role: role, RoleID: string(role),
	}
	return NewRouter(Deps{
		Tokens:                      tokens,
		RBAC:                        store,
		PermissionResolver:          NewPermissionResolver(store, nil),
		RateLimitTokens:             ratelimit.NewTokenBucket(),
		RateLimitConcurrency:        ratelimit.NewConcurrencyLimiter(),
		RateLimitDefaultRPS:         1000,
		RateLimitDefaultBurst:       1000,
		RateLimitDefaultConcurrency: 100,
	})
}

func getRoles(router http.Handler, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestListRoles_SystemRolesWithoutExtensions(t *testing.T) {
	store := rbactest.NewStore()

	if rec := getRoles(newRolesRouter(t, store, "t1", tenancy.RolePublisher), "/api/v1/tenants/t1/roles"); rec.Code != http.StatusForbidden {
		t.Fatalf("publisher: status = %d, want 403", rec.Code)
	}

	rec := getRoles(newRolesRouter(t, store, "t1", tenancy.RoleAdmin), "/api/v1/tenants/t1/roles")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Data []RoleResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Data) != len(systemRoles) {
		t.Fatalf("got %d roles, want the %d system roles", len(listed.Data), len(systemRoles))
	}
	for _, r := range listed.Data {
		if !r.IsSystem || len(r.Permissions) == 0 || r.MemberCount == nil || r.TokenCount == nil {
			t.Errorf("role %s: want a system role with permissions and counts, got %+v", r.Name, r)
		}
	}

	if rec := getRoles(newRolesRouter(t, store, "t2", tenancy.RoleAdmin), "/api/v1/tenants/t1/roles"); rec.Code == http.StatusOK {
		t.Fatalf("another tenant's list: status = %d, want a refusal", rec.Code)
	}
}

// An organization owner lists any of the organization's tenants' roles,
// custom ones included, whatever tenant (if any) they are working in.
func TestListOrgTenantRoles(t *testing.T) {
	store := rbactest.NewStore()
	if _, err := store.CreateRole(context.Background(), "t1", "deploy-bot", "", []string{string(rbac.PermissionOCIPublish)}); err != nil {
		t.Fatal(err)
	}
	deps := Deps{RBAC: store, Tenancy: &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1"},
		"x1": {ID: "x1", OrganizationID: "org2"},
	}}}
	call := func(tenantID string, perms map[string]struct{}) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		c.Params = gin.Params{{Key: "org_id", Value: "org1"}, {Key: "tenant_id", Value: tenantID}}
		c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", UserID: "u1", SessionID: "s1", Permissions: perms})
		listOrgTenantRolesHandler(deps)(c)
		return rec
	}
	owner := rbactest.Set(rbac.PermissionOrgTenantsRead)

	rec := call("t1", owner)
	var listed struct {
		Data []RoleResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	found := false
	for _, r := range listed.Data {
		found = found || r.Name == "deploy-bot"
	}
	if !found || len(listed.Data) != len(systemRoles)+1 {
		t.Fatalf("roles = %+v, want the system roles and deploy-bot", listed.Data)
	}
	if rec := call("x1", owner); rec.Code != http.StatusNotFound {
		t.Fatalf("another organization's tenant: status = %d, want 404", rec.Code)
	}
	if rec := call("t1", rbactest.Set()); rec.Code != http.StatusForbidden {
		t.Fatalf("without %s: status = %d, want 403", rbac.PermissionOrgTenantsRead, rec.Code)
	}
}

func TestGetRole_TenantScoped(t *testing.T) {
	store := rbactest.NewStore()
	custom, err := store.CreateRole(context.Background(), "t1", "deploy-bot", "", []string{string(rbac.PermissionOCIPublish)})
	if err != nil {
		t.Fatal(err)
	}

	own := newRolesRouter(t, store, "t1", tenancy.RoleAdmin)
	if rec := getRoles(own, "/api/v1/tenants/t1/roles/"+custom.ID); rec.Code != http.StatusOK {
		t.Fatalf("own custom role: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := getRoles(own, "/api/v1/tenants/t1/roles/admin"); rec.Code != http.StatusOK {
		t.Fatalf("system role: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := getRoles(own, "/api/v1/tenants/t1/roles/00000000-0000-0000-0000-000000000000"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing role: status = %d, want 404", rec.Code)
	}

	other := newRolesRouter(t, store, "t2", tenancy.RoleAdmin)
	if rec := getRoles(other, "/api/v1/tenants/t2/roles/"+custom.ID); rec.Code != http.StatusNotFound {
		t.Fatalf("another tenant's role: status = %d, want 404", rec.Code)
	}
}
