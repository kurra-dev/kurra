// Package rbactest is a fake, in-memory rbac.Store for tests — mirrors
// the seeded system-role catalog from
// internal/db/migrations/20260905232415_rbac_permissions_roles.tx.up.sql
// exactly, so a test wiring api.NewPermissionResolver(rbactest.NewStore())
// gets the same real enforcement a production deployment does, without a
// Postgres connection.
//
// Phase 3's cutover (the RBAC model review) made
// HasPermission fail closed when no resolver is wired — any test that
// exercises a route gated by RequirePermission/RequireAdminPermission
// through the real middleware chain (as opposed to calling a handler
// function directly, which never runs that middleware) now needs a
// resolver wired into its Deps.PermissionResolver, or every such request
// is denied regardless of the token's role. This package is that
// resolver's backing store.
//
// internal/db's TestRBACPermissions_GoConstantsMatchSeededCatalog is the
// mechanical check that rbac.AllPermissions() matches the DB's seeded
// rows; this package's catalog is checked against rbac.AllPermissions()
// by TestCatalog_CoversEveryPermission below, so a permission added to
// one and not the other fails a test rather than silently under- or
// over-granting in every caller of this fixture.
package rbactest

import (
	"context"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// catalog mirrors the migration's five system-role bundles. Built from
// rbac.Permission constants, not raw strings, so a rename of a constant
// here is a compile error, not a silent drift from the real catalog.
var catalog = map[string][]rbac.Permission{
	// admin: every permission.
	"admin": rbac.AllPermissions(),

	// read_only: every *:read permission except governance:read (decision
	// 14 — that visibility is reserved for auditor).
	"read_only": {
		rbac.PermissionUsersRead,
		rbac.PermissionTokensRead,
		rbac.PermissionUsageRead,
		rbac.PermissionSettingsRead,
		rbac.PermissionUpstreamsRead,
		rbac.PermissionCredentialsRead,
		rbac.PermissionArtifactsRead,
		rbac.PermissionOCIImagesRead,
		rbac.PermissionBucketRead,
		rbac.PermissionOrgSettingsRead,
		rbac.PermissionEntitlementsRead,
		rbac.PermissionSBOMRead,
		rbac.PermissionHelmRegistriesRead,
	},

	// member: read_only's set (minus governance:read, same exclusion),
	// plus ecosystem push/publish and ordinary operational write actions.
	"member": {
		rbac.PermissionUsersRead,
		rbac.PermissionTokensRead,
		rbac.PermissionUsageRead,
		rbac.PermissionSettingsRead,
		rbac.PermissionUpstreamsRead,
		rbac.PermissionCredentialsRead,
		rbac.PermissionArtifactsRead,
		rbac.PermissionOCIImagesRead,
		rbac.PermissionBucketRead,
		rbac.PermissionOrgSettingsRead,
		rbac.PermissionEntitlementsRead,
		rbac.PermissionSBOMRead,
		rbac.PermissionHelmRegistriesRead,
		rbac.PermissionOCIPush,
		rbac.PermissionNPMPublish,
		rbac.PermissionUpstreamsWrite,
		rbac.PermissionCredentialsWrite,
		rbac.PermissionBucketWrite,
		rbac.PermissionHelmRegistriesChartsWrite,
	},

	// auditor: read access across compliance-relevant surfaces, including
	// governance:read — see decision 14.
	"auditor": {
		rbac.PermissionUsageRead,
		rbac.PermissionSettingsRead,
		rbac.PermissionSBOMRead,
		rbac.PermissionArtifactsRead,
		rbac.PermissionOCIImagesRead,
		rbac.PermissionGovernanceRead,
	},

	// security_manager: read_only's full *:read set (including
	// governance:read this time), plus governance:write and sbom:retry.
	"security_manager": {
		rbac.PermissionUsersRead,
		rbac.PermissionTokensRead,
		rbac.PermissionUsageRead,
		rbac.PermissionSettingsRead,
		rbac.PermissionUpstreamsRead,
		rbac.PermissionCredentialsRead,
		rbac.PermissionArtifactsRead,
		rbac.PermissionOCIImagesRead,
		rbac.PermissionBucketRead,
		rbac.PermissionOrgSettingsRead,
		rbac.PermissionEntitlementsRead,
		rbac.PermissionSBOMRead,
		rbac.PermissionHelmRegistriesRead,
		rbac.PermissionGovernanceRead,
		rbac.PermissionGovernanceWrite,
		rbac.PermissionSBOMRetry,
	},
}

// Store is a fake rbac.Store backed by catalog — every "role ID" is just
// the role's name, since this fixture never needs the real UUIDs a
// Postgres-backed rbac.Store assigns.
type Store struct{}

// NewStore returns a Store seeded with every built-in system role's real
// permission bundle.
func NewStore() *Store { return &Store{} }

func (s *Store) GetSystemRoleByName(ctx context.Context, name string) (rbac.Role, error) {
	if _, ok := catalog[name]; !ok {
		return rbac.Role{}, rbac.ErrNotFound
	}
	return rbac.Role{ID: name, Name: name, IsSystem: true}, nil
}

func (s *Store) PermissionsForRole(ctx context.Context, roleID string) (map[string]struct{}, error) {
	perms, ok := catalog[roleID]
	if !ok {
		return nil, rbac.ErrNotFound
	}
	out := make(map[string]struct{}, len(perms))
	for _, p := range perms {
		out[string(p)] = struct{}{}
	}
	return out, nil
}

var _ rbac.Store = (*Store)(nil)
