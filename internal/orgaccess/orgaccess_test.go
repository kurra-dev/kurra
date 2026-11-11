package orgaccess_test

import (
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/rbac/rbactest"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

func keys(ps []rbac.Permission) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	slices.Sort(out)
	return out
}

func sorted(s ...string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}

// Owner holds every org-scoped catalog key, and nothing else from the
// catalog.
func TestOwnerHoldsEveryOrgScopedKey(t *testing.T) {
	owner := orgaccess.Permissions(tenancy.OrgRoleOwner)
	for _, p := range rbac.OrgScopedPermissions() {
		if !slices.Contains(owner, p) {
			t.Errorf("owner lacks org-scoped %q", p)
		}
	}
	for _, p := range owner {
		if e, ok := rbac.Lookup(string(p)); ok && e.Scope != rbac.ScopeOrg {
			t.Errorf("owner holds %q of scope %s", p, e.Scope)
		}
	}
}

func TestRoleBundles_MatchPinnedSets(t *testing.T) {
	viewer := rbactest.Keys(rbac.PermissionOrganizationsRead, rbac.PermissionOrgTenantsRead,
		rbac.PermissionOrgSettingsRead, rbac.PermissionEntitlementsRead)
	auditor := append(slices.Clone(viewer), rbactest.Keys(
		rbac.PermissionOrgMembershipsRead, rbac.PermissionSSOConnectionsRead, rbac.PermissionNetworkAllowlistRead,
		rbac.PermissionOrgWorkloadIdentityRead, rbac.PermissionOrgAuditRead, rbac.PermissionOrgJobsRead,
		rbac.PermissionOrgSecurityRead)...)
	for role, want := range map[tenancy.OrgRole][]string{
		tenancy.OrgRoleViewer:  viewer,
		tenancy.OrgRoleAuditor: auditor,
	} {
		if got := keys(orgaccess.Permissions(role)); !slices.Equal(got, sorted(want...)) {
			t.Errorf("%s = %v, want %v", role, got, sorted(want...))
		}
	}
}

// Each role holds everything the role below it does; auditor and viewer
// only read.
func TestRoleBundles_AreNestedAndReadOnlyBelowOwner(t *testing.T) {
	owner := orgaccess.Permissions(tenancy.OrgRoleOwner)
	auditor := orgaccess.Permissions(tenancy.OrgRoleAuditor)
	viewer := orgaccess.Permissions(tenancy.OrgRoleViewer)
	for _, p := range auditor {
		if !slices.Contains(owner, p) {
			t.Errorf("auditor holds %q, owner does not", p)
		}
	}
	for _, p := range viewer {
		if !slices.Contains(auditor, p) {
			t.Errorf("viewer holds %q, auditor does not", p)
		}
	}
	for _, p := range auditor {
		e, ok := rbac.Lookup(string(p))
		if !ok || e.Class != rbac.ClassRead || e.Scope != rbac.ScopeOrg {
			t.Errorf("auditor holds %q (%v), want only org-scoped reads", p, e)
		}
	}
}

func TestPermissions_UnknownRoleHoldsNothing(t *testing.T) {
	for _, role := range []tenancy.OrgRole{"", "admin", "superuser", "Owner"} {
		if got := orgaccess.Permissions(role); got != nil {
			t.Errorf("Permissions(%q) = %v, want nil", role, got)
		}
		if orgaccess.ValidRole(role) {
			t.Errorf("ValidRole(%q) = true", role)
		}
	}
	for _, role := range []tenancy.OrgRole{tenancy.OrgRoleOwner, tenancy.OrgRoleAuditor, tenancy.OrgRoleViewer} {
		if !orgaccess.ValidRole(role) {
			t.Errorf("ValidRole(%q) = false", role)
		}
	}
}

// A key registered outside the core catalog is org-scoped and held by owner
// only.
func TestRegisterOrgPermissions(t *testing.T) {
	const extra rbac.Permission = "orgaccess_test_extra:read"
	if orgaccess.IsOrgPermission(string(extra)) {
		t.Fatalf("%q is org-scoped before registration", extra)
	}
	orgaccess.RegisterOrgPermissions(extra, extra)
	if !orgaccess.IsOrgPermission(string(extra)) {
		t.Errorf("%q is not org-scoped after registration", extra)
	}
	owner := orgaccess.Permissions(tenancy.OrgRoleOwner)
	if n := len(slices.DeleteFunc(slices.Clone(owner), func(p rbac.Permission) bool { return p != extra })); n != 1 {
		t.Errorf("owner holds %q %d times, want once", extra, n)
	}
	for _, role := range []tenancy.OrgRole{tenancy.OrgRoleAuditor, tenancy.OrgRoleViewer} {
		if slices.Contains(orgaccess.Permissions(role), extra) {
			t.Errorf("%s holds the registered key", role)
		}
	}
	if !orgaccess.IsOrgPermission(string(rbac.PermissionOrgSettingsWrite)) || orgaccess.IsOrgPermission(string(rbac.PermissionSettingsWrite)) {
		t.Error("IsOrgPermission disagrees with the catalog")
	}
}

func TestLicensedRoles(t *testing.T) {
	if orgaccess.Licensed(tenancy.OrgRoleOwner) {
		t.Error("owner must be available without a licence")
	}
	if !orgaccess.Licensed(tenancy.OrgRoleAuditor) || !orgaccess.Licensed(tenancy.OrgRoleViewer) {
		t.Error("auditor and viewer need the advanced RBAC licence")
	}
}
