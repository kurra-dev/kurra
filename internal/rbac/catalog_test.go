package rbac

import "testing"

func TestAllPermissions_NoDuplicates(t *testing.T) {
	seen := map[Permission]bool{}
	for _, p := range AllPermissions() {
		if p == "" {
			t.Error("AllPermissions holds an empty key")
		}
		if seen[p] {
			t.Errorf("AllPermissions lists %q more than once", p)
		}
		seen[p] = true
	}
}

func TestScopedPermissions_AreInCatalog(t *testing.T) {
	all := map[Permission]bool{}
	for _, p := range AllPermissions() {
		all[p] = true
	}
	for name, list := range map[string][]Permission{
		"OrgScopedPermissions":      OrgScopedPermissions(),
		"RegistryScopedPermissions": RegistryScopedPermissions(),
		"PullPermissions":           PullPermissions(),
	} {
		seen := map[Permission]bool{}
		for _, p := range list {
			if !all[p] {
				t.Errorf("%s lists %q, which is not in AllPermissions", name, p)
			}
			if seen[p] {
				t.Errorf("%s lists %q more than once", name, p)
			}
			seen[p] = true
		}
	}
}

// A permission is scoped to an organization or to a registry, never both.
func TestOrgAndRegistryScopesDoNotOverlap(t *testing.T) {
	for _, p := range OrgScopedPermissions() {
		if IsRegistryScoped(string(p)) {
			t.Errorf("%q is both org-scoped and registry-scoped", p)
		}
	}
}
