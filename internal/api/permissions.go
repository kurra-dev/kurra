package api

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/rbac"
)

// permissionCacheTTL mirrors tenancy.settingsCacheTTL / oci.go's
// upstreamCacheTTL exactly — see
// the RBAC model review's decision 10: a role's
// permission bundle changing takes up to 30s to reach an already-issued
// token/session, the same accepted tradeoff already in production for
// tenant settings and upstream lookups.
const permissionCacheTTL = 30 * time.Second

// PermissionResolver resolves a role name to its permission set, backed
// by rbac.Store, cached with a permissionCacheTTL TTL — same short-TTL
// read-through shape as tenancy.CachedEffectiveSettings/oci.go's
// upstreamCache. Only resolves system roles (tenant_id IS NULL): a
// principal's Role field never names a tenant-custom role today (Phase
// 4's custom-role selection by name isn't wired onto auth.Principal
// yet), so that's the only lookup this needs.
type PermissionResolver struct {
	store rbac.Store

	mu      sync.Mutex
	entries map[string]cachedPermissions
}

type cachedPermissions struct {
	perms     map[string]struct{}
	expiresAt time.Time
}

// NewPermissionResolver wraps store with a permissionCacheTTL cache.
func NewPermissionResolver(store rbac.Store) *PermissionResolver {
	return &PermissionResolver{store: store, entries: make(map[string]cachedPermissions)}
}

// PermissionsForRoleName returns roleName's resolved permission set,
// serving a cached value when one hasn't expired yet.
func (r *PermissionResolver) PermissionsForRoleName(ctx context.Context, roleName string) (map[string]struct{}, error) {
	r.mu.Lock()
	entry, ok := r.entries[roleName]
	r.mu.Unlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry.perms, nil
	}

	role, err := r.store.GetSystemRoleByName(ctx, roleName)
	if err != nil {
		return nil, err
	}
	perms, err := r.store.PermissionsForRole(ctx, role.ID)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	r.entries[roleName] = cachedPermissions{perms: perms, expiresAt: time.Now().Add(permissionCacheTTL)}
	r.mu.Unlock()

	return perms, nil
}

// resolvePrincipalPermissions populates principal.Permissions from
// resolver — called from every with*Auth path (withToken, withAdminAuth,
// WithOCIAuth) right after token/session verification, the "resolve once
// at the choke point" pattern the architecture doc already uses for
// tenant_id. A no-op (leaving Permissions nil) when resolver is nil — no
// PermissionResolver wired into this deployment/test at all — or when
// the lookup fails: a transient DB error here shouldn't take down every
// authenticated request, and leaving Permissions nil just means this
// principal falls back entirely to whatever RequireRole/RequireAdminRole
// check still runs alongside the new permission check on the same route
// (see HasPermission's doc).
func resolvePrincipalPermissions(ctx context.Context, resolver *PermissionResolver, principal *auth.Principal) {
	if resolver == nil {
		return
	}
	perms, err := resolver.PermissionsForRoleName(ctx, string(principal.Role))
	if err != nil {
		slog.ErrorContext(ctx, "permission resolution failed", "role", principal.Role, "err", err)
		return
	}
	principal.Permissions = perms
}

// HasPermission reports whether principal's resolved permission set
// grants perm.
//
// A principal with no resolved set at all (Permissions == nil — no
// PermissionResolver wired into the with*Auth path that authenticated
// it, true of most of today's tests and any deployment mid-rollout)
// reports true unconditionally, deferring entirely to whatever
// RequireRole/RequireAdminRole check still runs alongside this one on
// the same route. That's deliberate: see
// the RBAC model review's Phase 2 "run old and new
// mechanisms side by side" directive — every migrated call site keeps
// its RequireRole/RequireAdminRole check and gains a RequirePermission/
// RequireAdminPermission check chained after it (decision recorded in
// this repo's rbac-1-4-phase2 work), not a replacement of it. With that
// pairing in place, a resolver that isn't wired (or a role the resolver
// doesn't yet recognize) can never widen access — the pre-existing role
// check still gates the request — while a permission-string typo can
// break a route without an emergency rollback: just stop wiring the
// resolver, or fix the catalog mapping, and the old check alone keeps
// serving traffic in the meantime.
//
// Once a real resolver has populated Permissions (even to a
// resolved-but-empty, non-nil set), this enforces for real: an
// authenticated principal whose role doesn't grant perm is denied.
func HasPermission(principal auth.Principal, perm string) bool {
	if principal.Permissions == nil {
		return true
	}
	_, ok := principal.Permissions[perm]
	return ok
}

// RequirePermission is HasPermission as ecosystem-route middleware —
// shares RequireRole's c.String-over-APIError posture (see its doc) for
// the same reason: this must never leak the admin API's structured
// envelope into an ecosystem protocol response. Admin routes use
// RequireAdminPermission instead.
func RequirePermission(perm string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !HasPermission(PrincipalFrom(c), perm) {
			c.String(http.StatusForbidden, "insufficient permission")
			c.Abort()
			return
		}
		c.Next()
	}
}

// RequireAdminPermission is RequirePermission for the admin API only —
// see contributing/api.md §4. Never registered on an ecosystem route.
func RequireAdminPermission(perm string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !HasPermission(PrincipalFrom(c), perm) {
			WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient permission")
			return
		}
		c.Next()
	}
}
