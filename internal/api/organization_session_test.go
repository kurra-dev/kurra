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
	"github.com/kurra-dev/kurra/internal/session"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// A session with no tenant reaches the organization's routes with its
// organization role's permissions and nothing else, is refused tenant routes
// with no_tenant, and is invalid once its user holds no organization role.
func TestWithAdminAuth_OrganizationSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	sessions := newFakeSwitchSessionStore()
	sessions.seed("owner", auth.Principal{UserID: "owner-u", OrganizationID: "org1", SessionID: "s-owner"})
	sessions.seed("former", auth.Principal{UserID: "former-u", OrganizationID: "org1", SessionID: "s-former"})
	memberships := newFakeOrgMemberships()
	memberships.m["owner-u/org1"] = tenancy.OrgRoleOwner

	engine := gin.New()
	engine.Use(withAdminAuth(newFakeTokenStore(), sessions,
		NewPermissionResolver(rbactest.NewStore(), nil, WithOrgMemberships(memberships))))
	permissions := func(c *gin.Context) {
		p := PrincipalFrom(c)
		c.JSON(http.StatusOK, gin.H{
			"tenant_settings": HasPermission(p, rbac.PermissionOrgTenantsWrite),
			"registries":      HasPermission(p, rbac.PermissionRegistriesRead),
		})
	}
	engine.GET("/api/v1/organizations/:org_id/tenants", permissions)
	engine.GET("/api/v1/me", permissions)
	engine.GET("/api/v1/tenants/:tenant_id/registries", permissions)

	call := func(cookie, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: cookie})
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}

	for _, path := range []string{"/api/v1/organizations/org1/tenants", "/api/v1/me"} {
		rec := call("owner", path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
		}
		var got map[string]bool
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if !got["tenant_settings"] || got["registries"] {
			t.Errorf("%s: permissions %v; want the organization role's keys only", path, got)
		}
	}

	rec := call("owner", "/api/v1/tenants/t1/registries")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("tenant route = %d, want 403", rec.Code)
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code != CodeNoTenant {
		t.Fatalf("tenant route body = %s, want code %s", rec.Body.String(), CodeNoTenant)
	}

	if rec := call("former", "/api/v1/organizations/org1/tenants"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no organization role = %d, want 401", rec.Code)
	}
}
