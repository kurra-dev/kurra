// Package rbac is the fine-grained permission/role model — see
// the RBAC model review. Distinct from tenancy.Role
// (the display-name a membership/token still carries for UI/audit
// purposes — see auth.Principal.Role's doc); since Phase 3's cutover,
// this package's resolved permission set is the only enforcement
// mechanism (internal/api's HasPermission/RequirePermission/
// RequireAdminPermission), not a fallback running alongside a role-rank
// check.
//
// Both the read paths (resolving a role's permission bundle, validating a
// role name from the admin API against the seeded system roles or a
// tenant's own custom roles) and the write side (Phase 4's
// create/update/delete a tenant's own role, gated by
// entitlement.FeatureCustomRoles at the admin-API layer, not here — this
// package has no opinion on licensing) live here.
package rbac

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when a requested role doesn't exist.
var ErrNotFound = errors.New("rbac: not found")

// ErrImmutable is returned by UpdateRole/DeleteRole when the addressed
// role is a system role (decision 12: system roles are never editable or
// deletable via the admin API, at any license tier). The admin API
// translates this to a 409 conflict, not a 500 — see
// the RBAC model review's Phase 4 task list.
var ErrImmutable = errors.New("rbac: role is immutable")

// ErrRoleInUse is returned by DeleteRole when a custom role is still
// referenced by a membership or token's role_id — the role_id FK stays
// Postgres's default RESTRICT (decision 8) precisely so this fails
// loudly. The admin API translates this to a 409 conflict, not a raw
// FK-violation 500.
var ErrRoleInUse = errors.New("rbac: role is still assigned to a membership or token")

// ErrDuplicateName is returned by CreateRole/UpdateRole when the new name
// collides with another role already visible to the same tenant (a
// system role, or one of the tenant's own custom roles) — the
// roles_name_key unique index enforces this at the DB level; the admin
// API translates the violation to a 409 conflict.
var ErrDuplicateName = errors.New("rbac: a role with this name already exists")

// ErrInvalidPermissionKey is returned by CreateRole/UpdateRole when
// permissionKeys names a key the permissions catalog doesn't have — the
// role_permissions.permission_key FK enforces this at the DB level; the
// admin API translates the violation to a 422 validation_error, not a
// raw FK-violation 500.
var ErrInvalidPermissionKey = errors.New("rbac: unknown permission key")

// ErrOrgScopedPermission is returned by CreateRole/UpdateRole when
// permissionKeys names a real catalog key, but one that only makes
// sense at the organization level (org_settings:*, organizations:*,
// tenants:*, org_tenants:*, entitlements:read — see
// OrgScopedPermissions) — every role this package creates is
// tenant-scoped (CreateRole takes a tenantID; there is no
// organization-scoped custom-role concept), so a tenant-scoped role
// granting one of these would let its holder act outside the tenant it
// was even created in. Distinct from ErrInvalidPermissionKey (that's an
// unknown key entirely; this is a real key, wrong scope) so the admin
// API can give a more specific 422 message than "unknown permission."
var ErrOrgScopedPermission = errors.New("rbac: permission is organization-scoped, not valid for a tenant role")

// PermissionInfo is a catalog entry's full wire shape (key, description and
// classification) — Phase 4's `GET /permissions` DTO. Distinct from the typed Permission
// string constants in permissions.go (decision 15): those are for
// Go-side call sites checking one specific permission, this is for
// listing the whole catalog with its human-readable descriptions. The
// catalog of permissions is fixed by kurra (seeded by migration), not
// tenant-definable; what varies per tenant (once FeatureCustomRoles is
// licensed, Phase 4) is which permissions a given role bundles together.
type PermissionInfo struct {
	Key         string `json:"key"`
	Description string `json:"description"`
	// VerbClass is the kind of action the permission grants.
	VerbClass VerbClass `json:"verb_class" swaggertype:"string" enums:"pull,publish,delete,read,write,action,admin"`
	// Scope is what the permission acts on: one registry, the tenant, or the
	// organization. An org permission is never valid in a custom role.
	Scope Scope `json:"scope" swaggertype:"string" enums:"registry,tenant,org"`
	// RegistryScoped is true when scope is registry: a token limited to
	// chosen registries may hold the permission.
	RegistryScoped bool `json:"registry_scoped"`
} //@name Permission

// NewPermissionInfo fills RegistryScoped from scope.
func NewPermissionInfo(key, description string, class VerbClass, scope Scope) PermissionInfo {
	return PermissionInfo{
		Key: key, Description: description,
		VerbClass: class, Scope: scope,
		RegistryScoped: scope == ScopeRegistry,
	}
}

// Role is a named bundle of permissions — a system role (TenantID nil,
// seeded by migration, immutable, available regardless of license) or a
// tenant-custom role (Phase 4, not yet creatable via any API).
type Role struct {
	ID          string
	TenantID    *string
	Name        string
	Description string
	IsSystem    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// RoleUsage is how many of a tenant's memberships and tokens carry one
// role — the same references that make DeleteRole fail with ErrRoleInUse.
type RoleUsage struct {
	Members int
	Tokens  int
}

// Store resolves roles and their permission bundles, and (Phase 4) reads
// and writes a tenant's own custom roles.
type Store interface {
	// GetSystemRoleByName resolves one of the built-in system roles
	// (tenant_id IS NULL) by name. ErrNotFound for any non-system-role
	// name — a tenant's own custom role is ResolveRoleForTenant's concern,
	// not this method's; kept separate because a handful of callers
	// (SSO's default_role, for instance) only ever mean a system role and
	// have no tenant to scope a custom-role lookup to.
	GetSystemRoleByName(ctx context.Context, name string) (Role, error)
	// ResolveRoleForTenant resolves name to either a system role or one of
	// tenantID's own custom roles — the tenant-aware lookup every
	// role-assignment path (creating/re-assigning a user's or token's
	// role) needs once custom roles exist, since a system-role-only
	// lookup can never find a tenant's own role. ErrNotFound if name
	// matches neither. See the RBAC model review's Phase
	// 4 task list, item 1.
	ResolveRoleForTenant(ctx context.Context, tenantID, name string) (Role, error)
	// PermissionsForRole returns the set of permission keys roleID
	// grants — works for a system role's id or a custom role's id alike,
	// since role_permissions doesn't distinguish the two.
	PermissionsForRole(ctx context.Context, roleID string) (map[string]struct{}, error)

	// ListPermissions returns the full permission catalog — backs
	// GET /permissions, deliberately available regardless of license (see
	// 1.4's "OSS vs. enterprise").
	ListPermissions(ctx context.Context) ([]PermissionInfo, error)
	// ListRoles returns every system role plus tenantID's own custom
	// roles — backs GET /tenants/:tenant_id/roles.
	ListRoles(ctx context.Context, tenantID string) ([]Role, error)
	// RoleUsageCounts returns, keyed by role id, how many of tenantID's
	// memberships and tokens (revoked ones included: the FK still blocks
	// a delete) carry each role, in one query. Roles nobody holds are
	// absent from the map.
	RoleUsageCounts(ctx context.Context, tenantID string) (map[string]RoleUsage, error)
	// GetRole looks up a role by id, system or custom, from any tenant.
	// Callers must separately confirm the result is either a system role
	// or belongs to the caller's own tenant before returning it to an API
	// client — this method itself does not tenant-scope, the same
	// "storage layer doesn't enforce caller identity" split every other
	// Store in this codebase keeps (see contributing/api.md's "404, not
	// 403, for a resource in another tenant" rule, applied by the
	// handler, not here).
	GetRole(ctx context.Context, id string) (Role, error)
	// CreateRole creates a new custom role (is_system always false) owned
	// by tenantID, bundling exactly permissionKeys. Returns
	// ErrInvalidPermissionKey if any key isn't in the permissions catalog,
	// ErrDuplicateName if the name collides with a role already visible
	// to tenantID (a system role, or one of its own).
	CreateRole(ctx context.Context, tenantID, name, description string, permissionKeys []string) (Role, error)
	// UpdateRole replaces a custom role's name, description, and
	// permission bundle wholesale (PUT semantics — not a merge).  Returns
	// ErrImmutable for a system role, ErrNotFound if id doesn't exist,
	// ErrInvalidPermissionKey / ErrDuplicateName as CreateRole.
	UpdateRole(ctx context.Context, id, name, description string, permissionKeys []string) (Role, error)
	// DeleteRole deletes a custom role. Returns ErrImmutable for a system
	// role, ErrNotFound if id doesn't exist, ErrRoleInUse if a membership
	// or token still holds it (decision 8 — the role_id FK stays
	// RESTRICT).
	DeleteRole(ctx context.Context, id string) error
}
