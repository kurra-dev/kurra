package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// TestHasPermission_UnresolvedFailsClosed covers Phase 3 cutover's
// decision (the RBAC model review, task step 3): once
// RequireRole/RequireAdminRole are gone, there is nothing left for an
// unresolved permission set to defer to, so HasPermission must deny
// rather than allow when Permissions is nil (no PermissionResolver
// wired) — undecidable must not mean allowed.
func TestHasPermission_UnresolvedFailsClosed(t *testing.T) {
	principal := auth.Principal{Role: "read_only"} // Permissions left nil
	if HasPermission(principal, rbac.PermissionCredentialsWrite) {
		t.Fatal("expected HasPermission to deny for an unresolved (nil) permission set")
	}
}

// TestHasPermission_ResolvedAllowsAndDenies covers real enforcement once
// a permission set has actually been resolved (even to a
// resolved-but-empty, non-nil set) — the two real permissions exercised
// here (credentials:write, users:write) come straight from 1.4's audited
// catalog.
func TestHasPermission_ResolvedAllowsAndDenies(t *testing.T) {
	principal := auth.Principal{
		Role:        "member",
		Permissions: map[string]struct{}{"credentials:write": {}, "artifacts:read": {}},
	}
	if !HasPermission(principal, rbac.PermissionCredentialsWrite) {
		t.Fatal("expected credentials:write to be granted")
	}
	if HasPermission(principal, rbac.PermissionUsersWrite) {
		t.Fatal("expected users:write to be denied — not in this principal's resolved set")
	}

	// A resolved-but-genuinely-empty set (as auditor's DB row for an
	// obscure permission would look) must still deny — nil and "empty
	// non-nil" are different states, see HasPermission's doc.
	empty := auth.Principal{Role: "read_only", Permissions: map[string]struct{}{}}
	if HasPermission(empty, rbac.PermissionArtifactsRead) {
		t.Fatal("expected a resolved-but-empty permission set to deny every permission")
	}
}

func TestRequirePermission_AllowAndDeny(t *testing.T) {
	allowed := auth.Principal{Permissions: map[string]struct{}{"npm:publish": {}}}
	c, rec := newRBACTestContext(allowed)
	RequirePermission(rbac.PermissionNPMPublish)(c)
	if c.IsAborted() {
		t.Fatalf("expected the gate to pass, got status %d", rec.Code)
	}

	denied := auth.Principal{Permissions: map[string]struct{}{}}
	c, rec = newRBACTestContext(denied)
	RequirePermission(rbac.PermissionNPMPublish)(c)
	if !c.IsAborted() || rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, aborted = %v, want 403 aborted", rec.Code, c.IsAborted())
	}
}

func TestRequireAdminPermission_AllowAndDeny(t *testing.T) {
	allowed := auth.Principal{Permissions: map[string]struct{}{"settings:write": {}}}
	c, rec := newRBACTestContext(allowed)
	RequireAdminPermission(rbac.PermissionSettingsWrite)(c)
	if c.IsAborted() {
		t.Fatalf("expected the gate to pass, got status %d", rec.Code)
	}

	denied := auth.Principal{Permissions: map[string]struct{}{}}
	c, rec = newRBACTestContext(denied)
	RequireAdminPermission(rbac.PermissionSettingsWrite)(c)
	if !c.IsAborted() || rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, aborted = %v, want 403 aborted", rec.Code, c.IsAborted())
	}
}

// countingRBACStore wraps an rbac.Store and counts calls to
// PermissionsForRole — backs the PermissionResolver caching test below.
type countingRBACStore struct {
	rbac.Store
	permsCalls    int
	permsToReturn map[string]struct{}
}

func (s *countingRBACStore) PermissionsForRole(ctx context.Context, roleID string) (map[string]struct{}, error) {
	s.permsCalls++
	return s.permsToReturn, nil
}

// TestPermissionResolver_CachesWithinTTL is the regression test for
// decision 10 in the RBAC model review: a role's
// permission set is cached for permissionCacheTTL (30s), not re-resolved
// on every call. Keyed by role_id (Phase 4, task list item 1), not role
// name — "role-read-only" stands in for a real roles.id here.
func TestPermissionResolver_CachesWithinTTL(t *testing.T) {
	store := &countingRBACStore{permsToReturn: map[string]struct{}{"artifacts:read": {}}}
	resolver := NewPermissionResolver(store, nil)
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		perms, err := resolver.PermissionsForRoleID(ctx, "role-read-only")
		if err != nil {
			t.Fatalf("PermissionsForRoleID: %v", err)
		}
		if _, ok := perms["artifacts:read"]; !ok {
			t.Fatalf("expected artifacts:read in resolved set, got %v", perms)
		}
	}
	if store.permsCalls != 1 {
		t.Fatalf("expected exactly 1 underlying PermissionsForRole call within the TTL, got %d", store.permsCalls)
	}

	// Force the cached entry to look expired (same technique as testing
	// tenancy.CachedEffectiveSettings would use) and confirm a re-query
	// happens — caching within the TTL, not forever.
	resolver.mu.Lock()
	entry := resolver.entries["role-read-only"]
	entry.expiresAt = time.Now().Add(-time.Second)
	resolver.entries["role-read-only"] = entry
	resolver.mu.Unlock()

	if _, err := resolver.PermissionsForRoleID(ctx, "role-read-only"); err != nil {
		t.Fatalf("PermissionsForRoleID after expiry: %v", err)
	}
	if store.permsCalls != 2 {
		t.Fatalf("expected a second underlying PermissionsForRole call after the cached entry expired, got %d", store.permsCalls)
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
