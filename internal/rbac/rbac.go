// Package rbac is the fine-grained permission/role model — see
// the RBAC model review. Distinct from tenancy.Role
// (the enum-backed role a membership/token still carries — see
// internal/api/rbac.go's roleRank), which stays live "side by side"
// with this package through Phase 2 and is only retired in Phase 3.
//
// Only the read paths Phase 2 needs live here: resolving a role's
// permission bundle, and validating a role name from the admin API
// against the seeded system roles. Phase 4's custom-role CRUD admin API
// adds the write side (create/update/delete a tenant's own role) later.
package rbac

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when a requested role doesn't exist.
var ErrNotFound = errors.New("rbac: not found")

// Permission is a fine-grained, fixed action grant a role can bundle —
// e.g. "upstreams:write". The catalog of permissions is fixed by kurra
// (seeded by migration), not tenant-definable; what varies per tenant
// (once FeatureCustomRoles is licensed, Phase 4) is which permissions a
// given role bundles together.
type Permission struct {
	Key         string `json:"key"`
	Description string `json:"description"`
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

// Store resolves roles and their permission bundles.
type Store interface {
	// GetSystemRoleByName resolves one of the five built-in system roles
	// (tenant_id IS NULL) by name — used by the admin API to validate a
	// `role` request field against the roles table instead of a
	// hardcoded enum check (see 1.4's "Admin API compatibility note").
	// Matching a tenant's own custom role by name is Phase 4's concern,
	// not handled here — ErrNotFound for any non-system-role name.
	GetSystemRoleByName(ctx context.Context, name string) (Role, error)
	// PermissionsForRole returns the set of permission keys roleID
	// grants.
	PermissionsForRole(ctx context.Context, roleID string) (map[string]struct{}, error)
}
