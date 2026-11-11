package rbac

import (
	"slices"
	"testing"
)

// The exact key sets the derived lists must keep. A change here is a change
// to who may do what, so it must be deliberate.
var (
	pinnedPull = []string{
		"oci:pull", "helm:pull", "npm:pull", "pypi:pull", "maven:pull", "nuget:pull",
		"go:pull", "cargo:pull", "rubygems:pull", "composer:pull", "terraform:pull",
		"apt:pull", "rpm:pull", "apk:pull", "homebrew:pull",
	}
	pinnedDelete = []string{
		"oci:delete", "helm:delete", "npm:delete", "pypi:delete", "maven:delete",
		"nuget:delete", "go:delete", "cargo:delete", "rubygems:delete",
		"composer:delete", "terraform:delete", "apt:delete", "rpm:delete",
		"apk:delete",
	}
	pinnedPublish = []string{
		"oci:publish", "helm:publish", "npm:publish", "maven:publish",
		"nuget:publish", "cargo:publish", "pypi:publish", "rubygems:publish",
		"go:publish", "terraform:publish", "composer:publish", "rpm:publish",
		"apt:publish", "apk:publish",
	}
	pinnedRegistryScoped = append(append(slices.Clone(pinnedPublish), pinnedPull...), pinnedDelete...)
	pinnedOrgScoped      = []string{
		"org_tenants:read", "org_tenants:write", "org_settings:read", "org_settings:write",
		"entitlements:read", "organizations:read", "organizations:write",
		"org_memberships:read", "org_memberships:write",
		"sso_connections:read", "sso_connections:write",
		"network_allowlist:read", "network_allowlist:write",
		"org_workload_identity:read", "org_audit:read",
		"org_jobs:read", "org_jobs:write", "org_security:read",
	}
	pinnedAll = append([]string{
		"users:read", "users:write", "sessions:revoke", "tokens:write",
		"usage:read", "settings:read", "settings:write",
		"credentials:read", "credentials:write", "artifacts:read", "oci_images:read",
		"bucket:read", "bucket:write", "bucket:test", "tokens:self", "org_tenants:read", "org_tenants:write",
		"org_settings:read", "org_settings:write", "entitlements:read", "oci:publish",
		"npm:publish", "maven:publish", "nuget:publish", "cargo:publish", "pypi:publish",
		"rubygems:publish", "governance:read", "governance:write", "sbom:read", "sbom:retry",
		"provenance:read", "provenance:write", "audit:read", "org_audit:read",
		"org_jobs:read", "org_jobs:write", "org_security:read", "org_memberships:read", "org_memberships:write", "sso_connections:read",
		"sso_connections:write", "upstream_access:write", "license_policy:read",
		"license_policy:write", "network_allowlist:read", "network_allowlist:write",
		"workload_identity:read", "workload_identity:write", "org_workload_identity:read", "roles:read", "roles:write",
		"organizations:read", "organizations:write", "tenants:read", "tenants:write",
		"service_principals:read", "service_principals:write", "registries:read", "registries:admin", "registries:hard_delete",
		"helm:publish", "go:publish", "terraform:publish", "composer:publish",
		"rpm:publish", "apt:publish", "apk:publish",
	}, append(slices.Clone(pinnedPull), pinnedDelete...)...)
)

func sortedKeys(ps []Permission) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	slices.Sort(out)
	return out
}

func sortedCopy(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}

func TestDerivedLists_MatchPinnedSets(t *testing.T) {
	for name, tc := range map[string]struct {
		got  []Permission
		want []string
	}{
		"AllPermissions":            {AllPermissions(), pinnedAll},
		"PullPermissions":           {PullPermissions(), pinnedPull},
		"PublishPermissions":        {PublishPermissions(), pinnedPublish},
		"RegistryScopedPermissions": {RegistryScopedPermissions(), pinnedRegistryScoped},
		"OrgScopedPermissions":      {OrgScopedPermissions(), pinnedOrgScoped},
	} {
		if got, want := sortedKeys(tc.got), sortedCopy(tc.want); !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
}

func TestScopePredicates_MatchPinnedSets(t *testing.T) {
	for _, k := range pinnedAll {
		if got, want := IsRegistryScoped(k), slices.Contains(pinnedRegistryScoped, k); got != want {
			t.Errorf("IsRegistryScoped(%q) = %v, want %v", k, got, want)
		}
		if got, want := IsOrgScoped(k), slices.Contains(pinnedOrgScoped, k); got != want {
			t.Errorf("IsOrgScoped(%q) = %v, want %v", k, got, want)
		}
	}
	for _, k := range []string{"", "billing:read", "npm", "nope:pull"} {
		if IsRegistryScoped(k) || IsOrgScoped(k) {
			t.Errorf("unknown key %q reported as scoped", k)
		}
	}
}
