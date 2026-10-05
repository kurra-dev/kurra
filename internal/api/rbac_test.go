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

// fakeOrgAccessChecker is a minimal OrgAccessChecker for exercising
// sameOrg without a membership store.
type fakeOrgAccessChecker struct {
	allow bool
	err   error
	// gotMin records the min passed on the most recent call, so tests can
	// assert sameOrg forwards it unchanged.
	gotMin tenancy.OrgRole
}

func (f *fakeOrgAccessChecker) CanActOnOrg(ctx context.Context, principal auth.Principal, organizationID string, min tenancy.OrgRole) (bool, error) {
	f.gotMin = min
	return f.allow, f.err
}

func TestSameOrg_NilOrgAccessFailsClosed(t *testing.T) {
	c, rec := newRBACTestContext(auth.Principal{OrganizationID: "org1", UserID: "u1", Role: tenancy.RoleAdmin})
	if sameOrg(c, Deps{}, "org1", tenancy.OrgRoleViewer) {
		t.Fatal("expected sameOrg to refuse with a nil OrgAccess, even for a matching org")
	}
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}

	c2, rec2 := newRBACTestContext(auth.Principal{OrganizationID: "org1"})
	if sameOrg(c2, Deps{}, "org2", tenancy.OrgRoleOwner) {
		t.Fatal("expected sameOrg to fail on org mismatch")
	}
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec2.Code)
	}
}

func TestSameOrg_OrgAccessCheckerConsulted(t *testing.T) {
	checker := &fakeOrgAccessChecker{allow: true}
	c, _ := newRBACTestContext(auth.Principal{OrganizationID: "org1"})
	if !sameOrg(c, Deps{OrgAccess: checker}, "org1", tenancy.OrgRoleOwner) {
		t.Fatal("expected sameOrg to pass when checker allows")
	}
	if checker.gotMin != tenancy.OrgRoleOwner {
		t.Fatalf("checker.gotMin = %q, want %q", checker.gotMin, tenancy.OrgRoleOwner)
	}

	checker2 := &fakeOrgAccessChecker{allow: false}
	c2, rec2 := newRBACTestContext(auth.Principal{OrganizationID: "org1"})
	if sameOrg(c2, Deps{OrgAccess: checker2}, "org1", tenancy.OrgRoleOwner) {
		t.Fatal("expected sameOrg to fail when checker denies")
	}
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec2.Code)
	}
}

func TestSameOrg_OrgAccessCheckerError(t *testing.T) {
	checker := &fakeOrgAccessChecker{err: context.DeadlineExceeded}
	c, rec := newRBACTestContext(auth.Principal{OrganizationID: "org1"})
	if sameOrg(c, Deps{OrgAccess: checker}, "org1", tenancy.OrgRoleOwner) {
		t.Fatal("expected sameOrg to fail when checker errors")
	}
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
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
