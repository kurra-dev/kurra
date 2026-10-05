package api

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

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

// PermissionResolver resolves a role_id to its permission set, backed by
// rbac.Store, cached with a permissionCacheTTL TTL — same short-TTL
// read-through shape as tenancy.CachedEffectiveSettings/oci.go's
// upstreamCache. Keyed by role_id, not role name (Phase 4,
// the RBAC model review's task list item 1): a role's
// name alone doesn't identify it uniquely once a tenant's own custom role
// can share a name with a system role (see
// rbac.Store.ResolveRoleForTenant's doc) — role_id, already present on
// every membership/token row since Phase 3's cutover, is the only
// identifier that works for a system role and a custom role alike.
type PermissionResolver struct {
	store  rbac.Store
	tracer trace.Tracer

	mu      sync.Mutex
	entries map[string]cachedPermissions
}

type cachedPermissions struct {
	perms     map[string]struct{}
	expiresAt time.Time
}

// NewPermissionResolver wraps store with a permissionCacheTTL cache. tp
// is optional — a nil tp (as every existing caller/test passes today)
// falls back to a genuine no-op tracer, same "unconditional and free"
// posture cache.WithObservability's tp param has. Pass internal/
// observability.Providers.TracerProvider from cmd/kurra to make
// PermissionsForRoleID's own cache-hit/miss span real.
func NewPermissionResolver(store rbac.Store, tp trace.TracerProvider) *PermissionResolver {
	if tp == nil {
		tp = tracenoop.NewTracerProvider()
	}
	return &PermissionResolver{store: store, tracer: tp.Tracer("kurra/api"), entries: make(map[string]cachedPermissions)}
}

// PermissionsForRoleID returns roleID's resolved permission set, serving
// a cached value when one hasn't expired yet. Works for a system role's
// id or a custom role's id alike — rbac.Store.PermissionsForRole doesn't
// distinguish the two.
func (r *PermissionResolver) PermissionsForRoleID(ctx context.Context, roleID string) (map[string]struct{}, error) {
	ctx, span := r.tracer.Start(ctx, "permissions.resolve", trace.WithAttributes(attribute.String("rbac.role_id", roleID)))
	defer span.End()

	r.mu.Lock()
	entry, ok := r.entries[roleID]
	r.mu.Unlock()
	if ok && time.Now().Before(entry.expiresAt) {
		span.SetAttributes(attribute.Bool("permissions.cache_hit", true))
		return entry.perms, nil
	}
	span.SetAttributes(attribute.Bool("permissions.cache_hit", false))

	perms, err := r.store.PermissionsForRole(ctx, roleID)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}

	r.mu.Lock()
	r.entries[roleID] = cachedPermissions{perms: perms, expiresAt: time.Now().Add(permissionCacheTTL)}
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
// authenticated request, and leaving Permissions nil just means
// HasPermission fails closed for this principal (see its doc). Resolves
// by principal.RoleID, not principal.Role's name (Phase 4) — see
// PermissionResolver's doc.
func resolvePrincipalPermissions(ctx context.Context, resolver *PermissionResolver, principal *auth.Principal) {
	if resolver == nil {
		return
	}
	// A token is bounded by its owner's live role, not the role it was
	// minted under, so a downgrade reaches tokens already issued.
	roleID := principal.RoleID
	if principal.TokenPermissions != nil && principal.OwnerRoleID != "" {
		roleID = principal.OwnerRoleID
	}
	perms, err := resolver.PermissionsForRoleID(ctx, roleID)
	if err != nil {
		slog.ErrorContext(ctx, "permission resolution failed", "role", principal.Role, "role_id", roleID, "err", err)
		return
	}
	principal.Permissions = effectivePermissions(principal.TokenPermissions, perms)
	if principal.TokenPermissions != nil && principal.RegistryScope != auth.RegistryScopeAll && principal.RegistryScope != "" {
		principal.Permissions = onlyRegistryScoped(principal.Permissions)
	}
}

// effectivePermissions is what a principal may do: its owner's permissions,
// narrowed to the token's own subset when it has one. A nil subset (a
// session, or a token store that predates scoping) leaves the owner's set
// as it is; an empty one grants nothing.
func effectivePermissions(subset, ceiling map[string]struct{}) map[string]struct{} {
	if subset == nil {
		return ceiling
	}
	out := make(map[string]struct{}, len(subset))
	for p := range subset {
		if _, ok := ceiling[p]; ok {
			out[p] = struct{}{}
		}
	}
	return out
}

// HasPermission reports whether principal's resolved permission set
// grants perm.
//
// A principal with no resolved set at all (Permissions == nil — no
// PermissionResolver wired into the with*Auth path that authenticated
// it) is denied — fail closed. This used to defer to whatever
// RequireRole/RequireAdminRole check ran alongside it during Phase 2's
// "run old and new mechanisms side by side" rollout (see
// the RBAC model review), but Phase 3's cutover deletes
// those checks entirely — once this is the only enforcement mechanism
// left, undecidable must not mean allowed. Every deployment and test
// exercising an RBAC-gated route must wire a real (or fake/in-memory)
// PermissionResolver now; see internal/rbac/rbactest for the shared test
// fixture mirroring the seeded system-role catalog.
//
// Once a real resolver has populated Permissions (even to a
// resolved-but-empty, non-nil set), this enforces for real: an
// authenticated principal whose role doesn't grant perm is denied.
func HasPermission(principal auth.Principal, perm rbac.Permission) bool {
	if principal.Permissions == nil {
		return false
	}
	_, ok := principal.Permissions[string(perm)]
	return ok
}

// RequirePermission is HasPermission as ecosystem-route middleware —
// shares RequireRole's c.String-over-APIError posture (see its doc) for
// the same reason: this must never leak the admin API's structured
// envelope into an ecosystem protocol response. Admin routes use
// RequireAdminPermission instead.
func RequirePermission(perm rbac.Permission) gin.HandlerFunc {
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
func RequireAdminPermission(perm rbac.Permission) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !HasPermission(PrincipalFrom(c), perm) {
			WriteError(c, http.StatusForbidden, CodeForbidden, "insufficient permission")
			return
		}
		c.Next()
	}
}

// listPermissionsHandler returns the full permission catalog — Phase 4
// (the RBAC model review). GET /permissions is
// registered with no RequireAdminPermission (see router.go's comment at
// the call site) — the catalog itself is non-sensitive and, per decision
// 9, available regardless of license so the web console can render it
// even for an unlicensed tenant's upsell panel.
//
// @Summary		List the permission catalog
// @Description	Every fine-grained permission a role (a built-in system role, or, once your
// @Description	organization is licensed for custom roles, a custom role) can be built from.
// @Description	Available to any authenticated principal, any role, any license tier.
// @Description	Each entry carries its verb_class (pull, publish, delete, read, write, action,
// @Description	admin) and scope (registry: acts on one registry; tenant: within the tenant;
// @Description	org: across the organization, never valid in a custom role). registry_scoped
// @Description	is scope == registry: only those permissions may be held by a token limited
// @Description	to chosen registries.
// @Tags			permissions
// @Produce		json
// @Security		BearerAuth
// @Success		200	{object}	object{data=[]rbac.PermissionInfo}
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/permissions [get]
func listPermissionsHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if deps.RBAC == nil {
			c.JSON(http.StatusOK, gin.H{"data": []rbac.PermissionInfo{}})
			return
		}
		perms, err := deps.RBAC.ListPermissions(c.Request.Context())
		if err != nil {
			WriteInternalError(c, err, "list permissions")
			return
		}
		c.JSON(http.StatusOK, gin.H{"data": perms})
	}
}
