package api

import (
	"context"
	"errors"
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
	"github.com/kurra-dev/kurra/internal/orgaccess"
	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// permissionCacheTTL is how long a change to a role's permission bundle, or
// to a user's organization role made through another process, takes to
// reach an already-issued token or session. Same TTL as the tenant settings
// and upstream caches.
const permissionCacheTTL = 30 * time.Second

// PermissionResolver resolves a principal's permissions: its tenant role's
// keys, by role_id, from rbac.Store, and its organization role's keys from
// the org memberships. Both lookups are cached for permissionCacheTTL. Keyed
// by role_id, not role name: a tenant's custom role can share a name with a
// system role.
type PermissionResolver struct {
	store  rbac.Store
	orgs   orgaccess.Reader
	tracer trace.Tracer

	mu       sync.Mutex
	entries  map[string]cachedPermissions
	orgRoles map[orgRoleKey]cachedOrgRole
}

type cachedPermissions struct {
	perms     map[string]struct{}
	expiresAt time.Time
}

type orgRoleKey struct{ userID, organizationID string }

// cachedOrgRole caches a membership lookup; an empty role means none.
type cachedOrgRole struct {
	role      tenancy.OrgRole
	expiresAt time.Time
}

// orgRoleCacheSweepAt is the cache size past which expired org roles are
// dropped on the next insert.
const orgRoleCacheSweepAt = 4096

// PermissionResolverOption configures a PermissionResolver.
type PermissionResolverOption func(*PermissionResolver)

// WithOrgMemberships resolves organization roles from orgs. Without it no
// principal holds an org-scoped permission.
func WithOrgMemberships(orgs orgaccess.Reader) PermissionResolverOption {
	return func(r *PermissionResolver) { r.orgs = orgs }
}

// NewPermissionResolver wraps store with a permissionCacheTTL cache. A nil
// tp falls back to a no-op tracer.
func NewPermissionResolver(store rbac.Store, tp trace.TracerProvider, opts ...PermissionResolverOption) *PermissionResolver {
	if tp == nil {
		tp = tracenoop.NewTracerProvider()
	}
	r := &PermissionResolver{
		store: store, tracer: tp.Tracer("kurra/api"),
		entries: make(map[string]cachedPermissions), orgRoles: make(map[orgRoleKey]cachedOrgRole),
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// OrgRole returns userID's role in organizationID, or "" when it has no
// membership, serving a cached answer when one hasn't expired yet.
func (r *PermissionResolver) OrgRole(ctx context.Context, userID, organizationID string) (tenancy.OrgRole, error) {
	if r.orgs == nil || userID == "" || organizationID == "" {
		return "", nil
	}
	ctx, span := r.tracer.Start(ctx, "permissions.resolve_org_role", trace.WithAttributes(attribute.String("organization_id", organizationID)))
	defer span.End()

	key := orgRoleKey{userID: userID, organizationID: organizationID}
	r.mu.Lock()
	entry, ok := r.orgRoles[key]
	r.mu.Unlock()
	if ok && time.Now().Before(entry.expiresAt) {
		span.SetAttributes(attribute.Bool("permissions.cache_hit", true))
		return entry.role, nil
	}
	span.SetAttributes(attribute.Bool("permissions.cache_hit", false))

	var role tenancy.OrgRole
	m, err := r.orgs.GetMembership(ctx, userID, organizationID)
	switch {
	case errors.Is(err, orgaccess.ErrNotFound):
	case err != nil:
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return "", err
	default:
		role = m.Role
	}

	now := time.Now()
	r.mu.Lock()
	if len(r.orgRoles) >= orgRoleCacheSweepAt {
		for k, e := range r.orgRoles {
			if !now.Before(e.expiresAt) {
				delete(r.orgRoles, k)
			}
		}
	}
	r.orgRoles[key] = cachedOrgRole{role: role, expiresAt: now.Add(permissionCacheTTL)}
	r.mu.Unlock()
	return role, nil
}

// ForgetOrgRole drops the cached role of userID in organizationID, so a
// membership change made through this process applies to the next request.
func (r *PermissionResolver) ForgetOrgRole(userID, organizationID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	delete(r.orgRoles, orgRoleKey{userID: userID, organizationID: organizationID})
	r.mu.Unlock()
}

// PermissionsForRoleID returns roleID's tenant permission set, serving a
// cached value when one hasn't expired yet. Org-scoped keys are dropped: a
// tenant role never grants one. The returned map is shared; never modify
// it.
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
	perms = withoutOrgPermissions(perms)

	r.mu.Lock()
	r.entries[roleID] = cachedPermissions{perms: perms, expiresAt: time.Now().Add(permissionCacheTTL)}
	r.mu.Unlock()

	return perms, nil
}

// resolvePrincipalPermissions populates principal.Permissions from
// resolver, called from every with*Auth path right after token or session
// verification. The set is the tenant role's keys plus the org-scoped keys
// of the principal's role in its own organization, narrowed to a token's
// own subset when it has one. A principal with no user, or a token limited
// to chosen registries, holds no org-scoped key. A service principal's token
// is bounded by the service principal's live role (OwnerRoleID) and holds
// only registry-scoped keys.
//
// A no-op (leaving Permissions nil, so HasPermission fails closed) when
// resolver is nil or the tenant role lookup fails. A failed org role lookup
// only withholds the org-scoped keys.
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
	if orgPerms := resolver.orgPermissions(ctx, principal); len(orgPerms) > 0 {
		ceiling := make(map[string]struct{}, len(perms)+len(orgPerms))
		for k := range perms {
			ceiling[k] = struct{}{}
		}
		for _, k := range orgPerms {
			ceiling[string(k)] = struct{}{}
		}
		perms = ceiling
	}
	principal.Permissions = effectivePermissions(principal.TokenPermissions, perms)
	// A service principal acts only on registries, whatever its role grows.
	if registryLimited(*principal) || principal.ServicePrincipalID != "" {
		principal.Permissions = onlyRegistryScoped(principal.Permissions)
	}
}

// withoutOrgPermissions returns perms without its org-scoped keys, copying
// only when there is one to drop.
func withoutOrgPermissions(perms map[string]struct{}) map[string]struct{} {
	if !hasOrgPermission(perms) {
		return perms
	}
	out := make(map[string]struct{}, len(perms))
	for k := range perms {
		if !orgaccess.IsOrgPermission(k) {
			out[k] = struct{}{}
		}
	}
	return out
}

func hasOrgPermission(perms map[string]struct{}) bool {
	for k := range perms {
		if orgaccess.IsOrgPermission(k) {
			return true
		}
	}
	return false
}

func registryLimited(p auth.Principal) bool {
	return p.TokenPermissions != nil && p.RegistryScope != auth.RegistryScopeAll && p.RegistryScope != ""
}

// orgPermissions returns the org-scoped keys principal's organization role
// grants, or nil when it could hold none anyway: no user, a token limited
// to registries, or a token minted without any org-scoped key.
func (r *PermissionResolver) orgPermissions(ctx context.Context, principal *auth.Principal) []rbac.Permission {
	if principal.UserID == "" || principal.OrganizationID == "" || registryLimited(*principal) {
		return nil
	}
	if principal.TokenPermissions != nil && !hasOrgPermission(principal.TokenPermissions) {
		return nil
	}
	role, err := r.OrgRole(ctx, principal.UserID, principal.OrganizationID)
	if err != nil {
		slog.ErrorContext(ctx, "organization role resolution failed", "organization_id", principal.OrganizationID, "err", err)
		return nil
	}
	return orgaccess.Permissions(role)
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
// @Description	org: across the organization, granted only by an organization role (owner,
// @Description	auditor, viewer), never by a tenant role, system or custom). registry_scoped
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
