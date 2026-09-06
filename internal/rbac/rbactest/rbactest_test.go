package rbactest

import (
	"context"
	"testing"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// TestCatalog_AdminHasEveryPermission guards against this fixture's
// "admin" bundle drifting from rbac.AllPermissions() as new permissions
// are added — admin must always be the full set.
func TestCatalog_AdminHasEveryPermission(t *testing.T) {
	store := NewStore()
	role, err := store.GetSystemRoleByName(context.Background(), "admin")
	if err != nil {
		t.Fatalf("GetSystemRoleByName(admin): %v", err)
	}
	perms, err := store.PermissionsForRole(context.Background(), role.ID)
	if err != nil {
		t.Fatalf("PermissionsForRole(admin): %v", err)
	}
	all := rbac.AllPermissions()
	if len(perms) != len(all) {
		t.Fatalf("admin has %d permissions, want %d (rbac.AllPermissions())", len(perms), len(all))
	}
	for _, p := range all {
		if _, ok := perms[string(p)]; !ok {
			t.Errorf("admin missing permission %q", p)
		}
	}
}

// TestCatalog_KnownRoleDistinctions spot-checks a few of the
// role-distinguishing grants from
// the RBAC model review's decision 14 (the
// governance:read/write split) — regression coverage for exactly the
// mistake that split exists to prevent (auditor gaining write power, or
// read_only/member gaining compliance visibility).
func TestCatalog_KnownRoleDistinctions(t *testing.T) {
	store := NewStore()
	get := func(t *testing.T, role string) map[string]struct{} {
		t.Helper()
		r, err := store.GetSystemRoleByName(context.Background(), role)
		if err != nil {
			t.Fatalf("GetSystemRoleByName(%s): %v", role, err)
		}
		perms, err := store.PermissionsForRole(context.Background(), r.ID)
		if err != nil {
			t.Fatalf("PermissionsForRole(%s): %v", role, err)
		}
		return perms
	}

	auditor := get(t, "auditor")
	if _, ok := auditor[string(rbac.PermissionGovernanceRead)]; !ok {
		t.Error("auditor should have governance:read")
	}
	if _, ok := auditor[string(rbac.PermissionGovernanceWrite)]; ok {
		t.Error("auditor should not have governance:write")
	}

	readOnly := get(t, "read_only")
	if _, ok := readOnly[string(rbac.PermissionGovernanceRead)]; ok {
		t.Error("read_only should not have governance:read")
	}

	member := get(t, "member")
	if _, ok := member[string(rbac.PermissionOCIPush)]; !ok {
		t.Error("member should have oci:push")
	}
	if _, ok := member[string(rbac.PermissionUsersWrite)]; ok {
		t.Error("member should not have users:write")
	}

	securityManager := get(t, "security_manager")
	if _, ok := securityManager[string(rbac.PermissionGovernanceWrite)]; !ok {
		t.Error("security_manager should have governance:write")
	}
	if _, ok := securityManager[string(rbac.PermissionUpstreamsWrite)]; ok {
		t.Error("security_manager should not have upstreams:write")
	}
}

func TestGetSystemRoleByName_UnknownReturnsNotFound(t *testing.T) {
	store := NewStore()
	if _, err := store.GetSystemRoleByName(context.Background(), "nonexistent"); err != rbac.ErrNotFound {
		t.Fatalf("err = %v, want rbac.ErrNotFound", err)
	}
}
