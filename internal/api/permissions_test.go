package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// TestHasPermission_UnresolvedDefersToOtherChecks covers the deliberate
// "run old and new mechanisms side by side" behavior documented on
// HasPermission: a principal whose permission set was never resolved
// (Permissions == nil — no PermissionResolver wired) must never be
// denied by HasPermission itself, since the RequireRole/RequireAdminRole
// check chained alongside it on the same route is what's still expected
// to gate the request in that case.
func TestHasPermission_UnresolvedDefersToOtherChecks(t *testing.T) {
	principal := auth.Principal{Role: "read_only"} // Permissions left nil
	if !HasPermission(principal, "upstreams:write") {
		t.Fatal("expected HasPermission to report true for an unresolved permission set, regardless of the permission asked for")
	}
}

// TestHasPermission_ResolvedAllowsAndDenies covers real enforcement once
// a permission set has actually been resolved (even to a
// resolved-but-empty, non-nil set) — the two real permissions exercised
// here (upstreams:write, users:write) come straight from 1.4's audited
// catalog.
func TestHasPermission_ResolvedAllowsAndDenies(t *testing.T) {
	principal := auth.Principal{
		Role:        "member",
		Permissions: map[string]struct{}{"upstreams:write": {}, "artifacts:read": {}},
	}
	if !HasPermission(principal, "upstreams:write") {
		t.Fatal("expected upstreams:write to be granted")
	}
	if HasPermission(principal, "users:write") {
		t.Fatal("expected users:write to be denied — not in this principal's resolved set")
	}

	// A resolved-but-genuinely-empty set (as auditor's DB row for an
	// obscure permission would look) must still deny — nil and "empty
	// non-nil" are different states, see HasPermission's doc.
	empty := auth.Principal{Role: "read_only", Permissions: map[string]struct{}{}}
	if HasPermission(empty, "artifacts:read") {
		t.Fatal("expected a resolved-but-empty permission set to deny every permission")
	}
}

func TestRequirePermission_AllowAndDeny(t *testing.T) {
	allowed := auth.Principal{Permissions: map[string]struct{}{"npm:publish": {}}}
	c, rec := newRBACTestContext(allowed)
	RequirePermission("npm:publish")(c)
	if c.IsAborted() {
		t.Fatalf("expected the gate to pass, got status %d", rec.Code)
	}

	denied := auth.Principal{Permissions: map[string]struct{}{}}
	c, rec = newRBACTestContext(denied)
	RequirePermission("npm:publish")(c)
	if !c.IsAborted() || rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, aborted = %v, want 403 aborted", rec.Code, c.IsAborted())
	}
}

func TestRequireAdminPermission_AllowAndDeny(t *testing.T) {
	allowed := auth.Principal{Permissions: map[string]struct{}{"settings:write": {}}}
	c, rec := newRBACTestContext(allowed)
	RequireAdminPermission("settings:write")(c)
	if c.IsAborted() {
		t.Fatalf("expected the gate to pass, got status %d", rec.Code)
	}

	denied := auth.Principal{Permissions: map[string]struct{}{}}
	c, rec = newRBACTestContext(denied)
	RequireAdminPermission("settings:write")(c)
	if !c.IsAborted() || rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, aborted = %v, want 403 aborted", rec.Code, c.IsAborted())
	}
}

// countingRBACStore wraps an rbac.Store and counts calls to each method —
// backs the PermissionResolver caching test below.
type countingRBACStore struct {
	rbac.Store
	getRoleCalls  int
	permsCalls    int
	permsToReturn map[string]struct{}
}

func (s *countingRBACStore) GetSystemRoleByName(ctx context.Context, name string) (rbac.Role, error) {
	s.getRoleCalls++
	return rbac.Role{ID: "role-" + name, Name: name}, nil
}

func (s *countingRBACStore) PermissionsForRole(ctx context.Context, roleID string) (map[string]struct{}, error) {
	s.permsCalls++
	return s.permsToReturn, nil
}

// TestPermissionResolver_CachesWithinTTL is the regression test for
// decision 10 in the RBAC model review: a role's
// permission set is cached for permissionCacheTTL (30s), not re-resolved
// on every call.
func TestPermissionResolver_CachesWithinTTL(t *testing.T) {
	store := &countingRBACStore{permsToReturn: map[string]struct{}{"artifacts:read": {}}}
	resolver := NewPermissionResolver(store)
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		perms, err := resolver.PermissionsForRoleName(ctx, "read_only")
		if err != nil {
			t.Fatalf("PermissionsForRoleName: %v", err)
		}
		if _, ok := perms["artifacts:read"]; !ok {
			t.Fatalf("expected artifacts:read in resolved set, got %v", perms)
		}
	}
	if store.getRoleCalls != 1 || store.permsCalls != 1 {
		t.Fatalf("expected exactly 1 underlying store call per method within the TTL, got GetSystemRoleByName=%d PermissionsForRole=%d", store.getRoleCalls, store.permsCalls)
	}

	// Force the cached entry to look expired (same technique as testing
	// tenancy.CachedEffectiveSettings would use) and confirm a re-query
	// happens — caching within the TTL, not forever.
	resolver.mu.Lock()
	entry := resolver.entries["read_only"]
	entry.expiresAt = time.Now().Add(-time.Second)
	resolver.entries["read_only"] = entry
	resolver.mu.Unlock()

	if _, err := resolver.PermissionsForRoleName(ctx, "read_only"); err != nil {
		t.Fatalf("PermissionsForRoleName after expiry: %v", err)
	}
	if store.getRoleCalls != 2 || store.permsCalls != 2 {
		t.Fatalf("expected a second underlying store call after the cached entry expired, got GetSystemRoleByName=%d PermissionsForRole=%d", store.getRoleCalls, store.permsCalls)
	}
}

// TestResolvePrincipalPermissions_NilResolverIsNoOp confirms a nil
// resolver (no PermissionResolver wired into this deployment/test)
// leaves Permissions nil rather than panicking or defaulting to an empty
// map — the distinction HasPermission relies on.
func TestResolvePrincipalPermissions_NilResolverIsNoOp(t *testing.T) {
	principal := auth.Principal{Role: "admin"}
	resolvePrincipalPermissions(context.Background(), nil, &principal)
	if principal.Permissions != nil {
		t.Fatalf("expected Permissions to stay nil with no resolver wired, got %v", principal.Permissions)
	}
}
