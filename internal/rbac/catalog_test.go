package rbac

import (
	"strings"
	"testing"
)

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

func TestCatalog_EntriesAreUniqueAndClassified(t *testing.T) {
	seen := map[Permission]bool{}
	for _, e := range Catalog() {
		if e.Key == "" {
			t.Error("catalog holds an empty key")
		}
		if seen[e.Key] {
			t.Errorf("catalog lists %q more than once", e.Key)
		}
		seen[e.Key] = true
		if !e.Class.Valid() {
			t.Errorf("%q has invalid class %q", e.Key, e.Class)
		}
		if !e.Scope.Valid() {
			t.Errorf("%q has invalid scope %q", e.Key, e.Scope)
		}
		if got, ok := Lookup(string(e.Key)); !ok || got != e {
			t.Errorf("Lookup(%q) = %v, %v; want %v", e.Key, got, ok, e)
		}
	}
	if _, ok := Lookup("billing:read"); ok {
		t.Error("billing:read is saas-only and must not be in the Go catalog")
	}
}

func TestVerbClassAndScope_Valid(t *testing.T) {
	for _, c := range []VerbClass{"", "Pull", "push", "manage"} {
		if c.Valid() {
			t.Errorf("VerbClass(%q).Valid() = true", c)
		}
	}
	for _, s := range []Scope{"", "Org", "global", "organization"} {
		if s.Valid() {
			t.Errorf("Scope(%q).Valid() = true", s)
		}
	}
}

// mirrorOnlyPullPrefixes are the pull permissions of ecosystems that can only
// be mirrored. A delete permission removes hosted packages, so they have none.
var mirrorOnlyPullPrefixes = map[string]bool{"homebrew": true}

// Every ecosystem that can be pulled from has its own registry-scoped delete
// permission, unless it can only be mirrored.
func TestEveryEcosystemHasDelete(t *testing.T) {
	for _, p := range PullPermissions() {
		eco, _, _ := strings.Cut(string(p), ":")
		e, ok := Lookup(eco + ":delete")
		if mirrorOnlyPullPrefixes[eco] {
			if ok {
				t.Errorf("%s:delete exists, but %s registries can only be mirrors", eco, eco)
			}
			continue
		}
		if !ok || e.Class != ClassDelete || e.Scope != ScopeRegistry {
			t.Errorf("%s:delete = %v, %v; want a registry-scoped delete permission", eco, e, ok)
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
