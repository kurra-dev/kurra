package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func TestMeHandler(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1", Name: "Production", Slug: "production"},
	}}
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
		"org1": {ID: "org1", Name: "Acme Corp"},
	}}
	deps := Deps{Tenancy: tenancyStore, Org: orgStore}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	c.Set(principalContextKey, auth.Principal{
		TenantID: "t1", OrganizationID: "org1", UserID: "u1", Role: tenancy.RoleAdmin,
	})

	meHandler(deps)(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var got meResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got.UserID != "u1" || got.Role == nil || *got.Role != "admin" {
		t.Fatalf("got user_id=%q role=%v, want u1/admin", got.UserID, got.Role)
	}
	if got.Tenant == nil || got.Tenant.Name != "Production" || got.Tenant.Slug != "production" {
		t.Fatalf("got tenant %+v, want name=Production slug=production", got.Tenant)
	}
	if got.Organization.Name != "Acme Corp" {
		t.Fatalf("got organization %+v, want name=Acme Corp", got.Organization)
	}
	if got.Login != "" || got.Name != "" || got.AvatarURL != "" {
		t.Fatalf("expected no profile fields with deps.Profile unset, got %+v", got)
	}
	if len(got.Permissions) != 0 {
		t.Fatalf("expected no permissions with principal.Permissions unset, got %v", got.Permissions)
	}
}

// An organization session has no tenant: tenant, role and token_lifetime are
// null or absent, and the organization is still reported.
func TestMeHandler_OrganizationSession(t *testing.T) {
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
		"org1": {ID: "org1", Name: "Acme Corp"},
	}}
	deps := Deps{Tenancy: &fakeAdminTenancyStore{}, Org: orgStore}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	c.Set(principalContextKey, auth.Principal{OrganizationID: "org1", UserID: "u1", SessionID: "s1"})

	meHandler(deps)(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if raw["tenant"] != nil || raw["role"] != nil {
		t.Fatalf("tenant = %v, role = %v; want both null", raw["tenant"], raw["role"])
	}
	if _, ok := raw["token_lifetime"]; ok {
		t.Fatal("token_lifetime present for a session with no tenant")
	}
	if o, _ := raw["organization"].(map[string]any); o["name"] != "Acme Corp" {
		t.Fatalf("organization = %v", raw["organization"])
	}
}

// TestMeHandler_IncludesResolvedPermissions covers the web console's
// permission-based nav gating (app-shell.tsx, package-detail.tsx) — it
// reads this field instead of Role, so a tenant's own custom role shows
// exactly what its bundle actually grants.
func TestMeHandler_IncludesResolvedPermissions(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1", Name: "Production", Slug: "production"},
	}}
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
		"org1": {ID: "org1", Name: "Acme Corp"},
	}}
	deps := Deps{Tenancy: tenancyStore, Org: orgStore}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	c.Set(principalContextKey, auth.Principal{
		TenantID: "t1", OrganizationID: "org1", UserID: "u1", Role: "Deploy Bot",
		Permissions: rbactest.Set(rbac.PermissionOCIPublish, rbac.PermissionNPMPublish),
	})

	meHandler(deps)(c)

	var got meResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	want := []string{string(rbac.PermissionNPMPublish), string(rbac.PermissionOCIPublish)} // sorted
	if len(got.Permissions) != len(want) || got.Permissions[0] != want[0] || got.Permissions[1] != want[1] {
		t.Fatalf("got permissions %v, want %v (sorted)", got.Permissions, want)
	}
}

func TestMeHandler_OrgRole(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1", Name: "Production", Slug: "production"},
	}}
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
		"org1": {ID: "org1", Name: "Acme Corp"},
	}}
	memberships := newFakeOrgMemberships()
	memberships.m["owner-u/org1"] = tenancy.OrgRoleOwner
	memberships.m["auditor-u/org1"] = tenancy.OrgRoleAuditor
	memberships.m["viewer-u/org1"] = tenancy.OrgRoleViewer
	memberships.m["sp-creator/org1"] = tenancy.OrgRoleOwner
	deps := Deps{
		Tenancy: tenancyStore, Org: orgStore,
		PermissionResolver: NewPermissionResolver(nil, nil, WithOrgMemberships(memberships)),
	}

	cases := []struct {
		name      string
		principal auth.Principal
		want      string // "" means null
	}{
		{"owner", auth.Principal{UserID: "owner-u"}, "owner"},
		{"auditor", auth.Principal{UserID: "auditor-u"}, "auditor"},
		{"viewer", auth.Principal{UserID: "viewer-u"}, "viewer"},
		{"no membership", auth.Principal{UserID: "nobody"}, ""},
		{"unattributed token", auth.Principal{}, ""},
		// A service principal never reports an org role, even with a user id
		// carried along.
		{"service principal", auth.Principal{UserID: "sp-creator", ServicePrincipalID: "sp1"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.principal
			p.TenantID, p.OrganizationID = "t1", "org1"
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
			c.Set(principalContextKey, p)
			meHandler(deps)(c)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			var raw map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatalf("unmarshal response: %v", err)
			}
			got, present := raw["org_role"]
			if !present {
				t.Fatalf("body = %s, want org_role always present", rec.Body.String())
			}
			if tc.want == "" {
				if got != nil {
					t.Fatalf("org_role = %v, want null", got)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("org_role = %v, want %q", got, tc.want)
			}
		})
	}

	t.Run("a failed lookup reports null", func(t *testing.T) {
		failing := newFakeOrgMemberships()
		failing.err = errors.New("db down")
		deps := deps
		deps.PermissionResolver = NewPermissionResolver(nil, nil, WithOrgMemberships(failing))
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		c.Set(principalContextKey, auth.Principal{TenantID: "t1", OrganizationID: "org1", UserID: "owner-u"})
		meHandler(deps)(c)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var got meResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if got.OrgRole != nil {
			t.Fatalf("org_role = %q, want null", *got.OrgRole)
		}
	})
}

// fakeProfileResolver is a minimal ProfileResolver — ResolveProfile
// returns whatever fixed Profile it was constructed with for any
// userID, or "not found" if none was given.
type fakeProfileResolver struct {
	profile Profile
	found   bool
	err     error
}

func (r fakeProfileResolver) ResolveProfile(ctx context.Context, userID string) (Profile, bool, error) {
	return r.profile, r.found, r.err
}

func TestMeHandler_ResolvesProfile(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1", Name: "Production", Slug: "production"},
	}}
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
		"org1": {ID: "org1", Name: "Acme Corp"},
	}}
	deps := Deps{
		Tenancy: tenancyStore,
		Org:     orgStore,
		Profile: fakeProfileResolver{profile: Profile{Login: "octocat", Name: "The Octocat", AvatarURL: "https://example.com/a.png"}, found: true},
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	c.Set(principalContextKey, auth.Principal{
		TenantID: "t1", OrganizationID: "org1", UserID: "u1", Role: tenancy.RoleAdmin,
	})

	meHandler(deps)(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	var got meResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got.Login != "octocat" || got.Name != "The Octocat" || got.AvatarURL != "https://example.com/a.png" {
		t.Fatalf("got profile fields %+v, want the resolver's fixed Profile", got)
	}
}

// TestMeHandler_ProfileResolutionFailureIsNonFatal checks that a
// ProfileResolver error doesn't fail the whole /me call — see
// meHandler's doc on why this is best-effort.
func TestMeHandler_ProfileResolutionFailureIsNonFatal(t *testing.T) {
	tenancyStore := &fakeAdminTenancyStore{tenants: map[string]tenancy.Tenant{
		"t1": {ID: "t1", OrganizationID: "org1", Name: "Production", Slug: "production"},
	}}
	orgStore := &fakeAdminOrgStore{organizations: map[string]org.Organization{
		"org1": {ID: "org1", Name: "Acme Corp"},
	}}
	deps := Deps{
		Tenancy: tenancyStore,
		Org:     orgStore,
		Profile: fakeProfileResolver{err: errors.New("db unavailable")},
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	c.Set(principalContextKey, auth.Principal{
		TenantID: "t1", OrganizationID: "org1", UserID: "u1", Role: tenancy.RoleAdmin,
	})

	meHandler(deps)(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 despite the profile resolver erroring (body: %s)", rec.Code, rec.Body.String())
	}
}
