package rbactest

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// The admin bundle is every permission that is not org-scoped, so it keeps
// up with new permissions and never holds an org-scoped one.
func TestCatalog_AdminHasEveryTenantPermission(t *testing.T) {
	store := NewStore()
	role, err := store.GetSystemRoleByName(context.Background(), "admin")
	if err != nil {
		t.Fatalf("GetSystemRoleByName(admin): %v", err)
	}
	perms, err := store.PermissionsForRole(context.Background(), role.ID)
	if err != nil {
		t.Fatalf("PermissionsForRole(admin): %v", err)
	}
	want := 0
	for _, p := range rbac.AllPermissions() {
		_, held := perms[string(p)]
		if rbac.IsOrgScoped(string(p)) {
			if held {
				t.Errorf("admin holds org-scoped %q", p)
			}
			continue
		}
		want++
		if !held {
			t.Errorf("admin missing permission %q", p)
		}
	}
	if len(perms) != want {
		t.Fatalf("admin has %d permissions, want %d", len(perms), want)
	}
}

// No system role holds an org-scoped permission.
func TestCatalog_NoSystemRoleHoldsOrgScoped(t *testing.T) {
	store := NewStore()
	for name := range catalog {
		perms, err := store.PermissionsForRole(context.Background(), name)
		if err != nil {
			t.Fatalf("PermissionsForRole(%s): %v", name, err)
		}
		for k := range perms {
			if rbac.IsOrgScoped(k) {
				t.Errorf("%s holds org-scoped %q", name, k)
			}
		}
	}
}

// TestCatalog_KnownRoleDistinctions spot-checks role-distinguishing
// grants: auditor never gains write power, and reader/publisher never gain
// compliance visibility.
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

	reader := get(t, "reader")
	if _, ok := reader[string(rbac.PermissionGovernanceRead)]; ok {
		t.Error("reader should not have governance:read")
	}

	publisher := get(t, "publisher")
	if _, ok := publisher[string(rbac.PermissionOCIPublish)]; !ok {
		t.Error("publisher should have oci:publish")
	}
	if _, ok := publisher[string(rbac.PermissionUsersWrite)]; ok {
		t.Error("publisher should not have users:write")
	}
	for _, p := range []rbac.Permission{
		rbac.PermissionBucketWrite, rbac.PermissionCredentialsWrite,
		rbac.PermissionRegistriesAdmin,
	} {
		if _, ok := publisher[string(p)]; ok {
			t.Errorf("publisher should not have %s", p)
		}
	}

	securityManager := get(t, "security_manager")
	if _, ok := securityManager[string(rbac.PermissionGovernanceWrite)]; !ok {
		t.Error("security_manager should have governance:write")
	}
	if _, ok := securityManager[string(rbac.PermissionCredentialsWrite)]; ok {
		t.Error("security_manager should not have credentials:write")
	}
}

var ecosystems = []string{
	"oci", "helm", "npm", "pypi", "maven", "nuget", "go", "cargo",
	"rubygems", "composer", "terraform", "apt", "rpm", "apk",
}

func perEcosystem(verb string) []string {
	out := make([]string, len(ecosystems))
	for i, e := range ecosystems {
		out[i] = e + ":" + verb
	}
	return out
}

// Each non-admin system role holds exactly these keys, written out by hand
// so a change to a bundle has to be made here too.
func TestCatalog_SystemRoleBundlesAreExact(t *testing.T) {
	contentRead := []string{"registries:read", "artifacts:read", "oci_images:read", "sbom:read", "provenance:read", "tenants:read"}
	want := map[string][]string{
		// Homebrew registries are only ever mirrors: there is nothing to publish.
		"reader": slices.Concat(contentRead, perEcosystem("pull"), []string{"homebrew:pull", "tokens:self"}),
		"publisher": slices.Concat(contentRead, perEcosystem("pull"), perEcosystem("publish"),
			[]string{"homebrew:pull", "tokens:self"}),
		"auditor": slices.Concat(contentRead, []string{
			"settings:read", "usage:read", "governance:read", "license_policy:read", "audit:read",
			"users:read", "service_principals:read", "workload_identity:read", "roles:read", "credentials:read", "bucket:read",
		}),
		"security_manager": slices.Concat(contentRead, []string{
			"settings:read", "usage:read", "governance:read", "governance:write", "sbom:retry",
			"provenance:write", "license_policy:read", "license_policy:write", "audit:read",
			"workload_identity:read",
		}),
	}
	store := NewStore()
	for role, keys := range want {
		perms, err := store.PermissionsForRole(context.Background(), role)
		if err != nil {
			t.Fatalf("PermissionsForRole(%s): %v", role, err)
		}
		got := slices.Sorted(maps.Keys(perms))
		w := slices.Sorted(slices.Values(keys))
		if !slices.Equal(got, w) {
			t.Errorf("%s = %v\nwant %v", role, got, w)
		}
	}
}

// Only admin holds the permissions that delete content, change tenant
// configuration, manage people and tokens, or reach outside kurra.
func TestCatalog_AdminOnlyPermissions(t *testing.T) {
	adminOnly := slices.Concat(perEcosystem("delete"), []string{
		"registries:admin", "registries:hard_delete", "users:write", "sessions:revoke",
		"tokens:write", "roles:write", "credentials:write", "bucket:write", "bucket:test",
		"settings:write", "tenants:write",
	})
	store := NewStore()
	for _, role := range []string{"publisher", "reader", "auditor", "security_manager"} {
		perms, err := store.PermissionsForRole(context.Background(), role)
		if err != nil {
			t.Fatalf("PermissionsForRole(%s): %v", role, err)
		}
		for _, k := range adminOnly {
			if _, ok := perms[k]; ok {
				t.Errorf("%s holds %s", role, k)
			}
		}
	}
}

// provenance:read is informational, so every system role holds it, as the
// migration grants.
func TestCatalog_ProvenanceReadHeldBroadly(t *testing.T) {
	store := NewStore()
	for _, role := range []string{"admin", "publisher", "reader", "auditor", "security_manager"} {
		perms, err := store.PermissionsForRole(context.Background(), role)
		if err != nil {
			t.Fatalf("PermissionsForRole(%s): %v", role, err)
		}
		if _, ok := perms[string(rbac.PermissionProvenanceRead)]; !ok {
			t.Errorf("%s should have provenance:read", role)
		}
	}
}

func TestGetSystemRoleByName_UnknownReturnsNotFound(t *testing.T) {
	store := NewStore()
	if _, err := store.GetSystemRoleByName(context.Background(), "nonexistent"); err != rbac.ErrNotFound {
		t.Fatalf("err = %v, want rbac.ErrNotFound", err)
	}
}

// TestCreateRole_RejectsOrgScopedPermission guards the fix this session
// made for a real gap: a tenant-scoped custom role used to be able to
// persist an organization-level permission (e.g. organizations:write)
// with nothing rejecting it, since ErrInvalidPermissionKey only ever
// caught a key the catalog doesn't recognize at all — an org-scoped key
// is a perfectly real catalog entry, just the wrong scope for a role
// CreateRole always creates as tenant-scoped.
func TestCreateRole_RejectsOrgScopedPermission(t *testing.T) {
	store := NewStore()
	_, err := store.CreateRole(context.Background(), "tenant-1", "Org Peeker", "",
		[]string{string(rbac.PermissionArtifactsRead), string(rbac.PermissionOrganizationsWrite)})
	if err != rbac.ErrOrgScopedPermission {
		t.Fatalf("err = %v, want rbac.ErrOrgScopedPermission", err)
	}
}

func TestUpdateRole_RejectsOrgScopedPermission(t *testing.T) {
	store := NewStore()
	role, err := store.CreateRole(context.Background(), "tenant-1", "Starts Fine", "", []string{string(rbac.PermissionArtifactsRead)})
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	_, err = store.UpdateRole(context.Background(), role.ID, role.Name, role.Description,
		[]string{string(rbac.PermissionOrgSettingsRead)})
	if err != rbac.ErrOrgScopedPermission {
		t.Fatalf("err = %v, want rbac.ErrOrgScopedPermission", err)
	}
}
