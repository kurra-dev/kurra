package rbactest

import "github.com/kurra-dev/kurra/internal/rbac"

// Keys returns perms as the plain strings auth.TokenScope.Permissions and
// Store.CreateRole take.
func Keys(perms ...rbac.Permission) []string {
	out := make([]string, len(perms))
	for i, p := range perms {
		out[i] = string(p)
	}
	return out
}

// Set returns perms as the set auth.Principal.Permissions holds.
func Set(perms ...rbac.Permission) map[string]struct{} {
	out := make(map[string]struct{}, len(perms))
	for _, p := range perms {
		out[string(p)] = struct{}{}
	}
	return out
}
