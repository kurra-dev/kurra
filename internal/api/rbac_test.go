package api

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func newRBACTestContext(principal auth.Principal) (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Set(principalContextKey, principal)
	return c, rec
}

// TestRequirePermission_RoleDistinctions is the Phase 3 cutover
// replacement for the old roleRank-based RequireRole/RequireAdminRole
// coverage (the RBAC model review, task step 4) — same
// role pairs, now exercised through the permission-resolved path via
// rbactest's fixture instead of a rank comparison.
func TestRequirePermission_RoleDistinctions(t *testing.T) {
	cases := []struct {
		name string
		role tenancy.Role
		perm rbac.Permission
		want int // expected status if it fails, or 200 if it should pass
	}{
		{"admin passes a governance:write gate", tenancy.RoleAdmin, rbac.PermissionGovernanceWrite, http.StatusOK},
		{"security_manager passes a governance:write gate", tenancy.RoleSecurityManager, rbac.PermissionGovernanceWrite, http.StatusOK},
		{"publisher fails a governance:write gate", tenancy.RolePublisher, rbac.PermissionGovernanceWrite, http.StatusForbidden},
		{"security_manager fails a users:write gate", tenancy.RoleSecurityManager, rbac.PermissionUsersWrite, http.StatusForbidden},
		{"reader fails a credentials:write gate", tenancy.RoleReader, rbac.PermissionCredentialsWrite, http.StatusForbidden},
	}
	resolver := NewPermissionResolver(rbactest.NewStore(), nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// rbactest's system-role "id" is just the role's name — see
			// its doc — so RoleID doubles as the role name here, unlike a
			// real deployment's opaque UUID.
			principal := auth.Principal{Role: tc.role, RoleID: string(tc.role)}
			resolvePrincipalPermissions(context.Background(), resolver, &principal)
			c, rec := newRBACTestContext(principal)
			RequireAdminPermission(tc.perm)(c)
			if tc.want == http.StatusOK {
				if c.IsAborted() {
					t.Fatalf("expected the gate to pass (no abort), got status %d", rec.Code)
				}
				return
			}
			if !c.IsAborted() || rec.Code != tc.want {
				t.Fatalf("status = %d, aborted = %v, want %d aborted", rec.Code, c.IsAborted(), tc.want)
			}
		})
	}
}

func TestRequireOrgPermission(t *testing.T) {
	owner := withOrgRolePermissions(auth.Principal{OrganizationID: "org1", UserID: "u1"}, tenancy.OrgRoleOwner)
	tenantAdmin := principalOf(t, tenancy.RoleAdmin)
	tenantAdmin.OrganizationID, tenantAdmin.UserID = "org1", "u2"
	cases := []struct {
		name      string
		principal auth.Principal
		orgID     string
		want      bool
	}{
		{"owner of the path organization", owner, "org1", true},
		{"owner of another organization", owner, "org2", false},
		{"empty path organization", owner, "", false},
		{"tenant admin without an organization role", tenantAdmin, "org1", false},
		{"unresolved permissions", auth.Principal{OrganizationID: "org1", UserID: "u1"}, "org1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newRBACTestContext(tc.principal)
			if got := RequireOrgPermission(c, tc.orgID, rbac.PermissionOrgSettingsWrite); got != tc.want {
				t.Fatalf("RequireOrgPermission = %v, want %v", got, tc.want)
			}
			if !tc.want && rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
		})
	}
}

// principalOf resolves a principal holding the system tenant role through
// the rbactest fixture.
func principalOf(t *testing.T, role tenancy.Role) auth.Principal {
	t.Helper()
	p := auth.Principal{Role: role, RoleID: string(role)}
	resolvePrincipalPermissions(context.Background(), NewPermissionResolver(rbactest.NewStore(), nil), &p)
	if p.Permissions == nil {
		t.Fatalf("resolve %s: no permissions", role)
	}
	return p
}

// fakeUpstreamAccessChecker is a minimal UpstreamAccessChecker for
// exercising RequireUpstreamAccess.
type fakeUpstreamAccessChecker struct {
	allow      bool
	err        error
	gotIP      net.IP
	gotToken   string
	upstreamID string
}

func (f *fakeUpstreamAccessChecker) Allowed(ctx context.Context, upstreamID string, principal auth.Principal, remoteIP net.IP) (bool, error) {
	f.upstreamID = upstreamID
	f.gotIP = remoteIP
	f.gotToken = principal.TokenID
	return f.allow, f.err
}

func TestRequireUpstreamAccess_NilIsNoop(t *testing.T) {
	c, rec := newRBACTestContext(auth.Principal{})
	RequireUpstreamAccess(Deps{}, "up1")(c)
	if c.IsAborted() {
		t.Fatalf("expected no-op with nil UpstreamAccess, got status %d", rec.Code)
	}
}

func TestRequireUpstreamAccess_DeniedReturns403(t *testing.T) {
	checker := &fakeUpstreamAccessChecker{allow: false}
	c, rec := newRBACTestContext(auth.Principal{TokenID: "tok1"})
	c.Request.RemoteAddr = "203.0.113.5:1234"
	RequireUpstreamAccess(Deps{UpstreamAccess: checker}, "up1")(c)
	if !c.IsAborted() || rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, aborted = %v, want 403 aborted", rec.Code, c.IsAborted())
	}
	if checker.upstreamID != "up1" {
		t.Fatalf("upstreamID = %q, want up1", checker.upstreamID)
	}
	if checker.gotToken != "tok1" {
		t.Fatalf("gotToken = %q, want tok1", checker.gotToken)
	}
	if checker.gotIP.String() != "203.0.113.5" {
		t.Fatalf("gotIP = %v, want 203.0.113.5", checker.gotIP)
	}
}

func TestRequireUpstreamAccess_AllowedContinues(t *testing.T) {
	checker := &fakeUpstreamAccessChecker{allow: true}
	c, rec := newRBACTestContext(auth.Principal{})
	c.Request.RemoteAddr = "203.0.113.5:1234"
	RequireUpstreamAccess(Deps{UpstreamAccess: checker}, "up1")(c)
	if c.IsAborted() {
		t.Fatalf("expected no abort when allowed, got status %d", rec.Code)
	}
}

func TestRequireUpstreamAccess_CheckerError(t *testing.T) {
	checker := &fakeUpstreamAccessChecker{err: context.DeadlineExceeded}
	c, rec := newRBACTestContext(auth.Principal{})
	c.Request.RemoteAddr = "203.0.113.5:1234"
	RequireUpstreamAccess(Deps{UpstreamAccess: checker}, "up1")(c)
	if !c.IsAborted() || rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, aborted = %v, want 500 aborted", rec.Code, c.IsAborted())
	}
}
