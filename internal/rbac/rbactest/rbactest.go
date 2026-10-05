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
	"fmt"
	"strings"
	"sync"
	"time"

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
		rbac.PermissionOrganizationsRead,
		rbac.PermissionTenantsRead,
		rbac.PermissionOrgTenantsRead,
		rbac.PermissionProvenanceRead,
		rbac.PermissionOCIPull,
		rbac.PermissionHelmRead,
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
		rbac.PermissionOrganizationsRead,
		rbac.PermissionTenantsRead,
		rbac.PermissionOrgTenantsRead,
		rbac.PermissionOCIPush,
		rbac.PermissionNPMPublish,
		rbac.PermissionMavenPublish,
		rbac.PermissionNuGetPublish,
		rbac.PermissionCargoPublish,
		rbac.PermissionPyPIPublish,
		rbac.PermissionRubyGemsPublish,
		rbac.PermissionUpstreamsWrite,
		rbac.PermissionCredentialsWrite,
		rbac.PermissionBucketWrite,
		rbac.PermissionHelmRegistriesChartsWrite,
		rbac.PermissionGoModulesWrite,
		rbac.PermissionTerraformModulesWrite,
		rbac.PermissionComposerPackagesWrite,
		rbac.PermissionRPMPackagesWrite,
		rbac.PermissionAptPackagesWrite,
		rbac.PermissionApkPackagesWrite,
		rbac.PermissionProvenanceRead,
		rbac.PermissionOCIPull,
		rbac.PermissionHelmRead,
		rbac.PermissionHelmPush,
	},

	// auditor: read access across compliance-relevant surfaces, including
	// governance:read — see decision 14 — and, since Phase 4, roles:read
	// (a role's definition is compliance-relevant, editing it is not).
	// organizations:read/tenants:read are basic identifying metadata, not
	// privileged config — same posture as settings:read above.
	"auditor": {
		rbac.PermissionUsageRead,
		rbac.PermissionSettingsRead,
		rbac.PermissionSBOMRead,
		rbac.PermissionArtifactsRead,
		rbac.PermissionOCIImagesRead,
		rbac.PermissionGovernanceRead,
		rbac.PermissionRolesRead,
		rbac.PermissionOrganizationsRead,
		rbac.PermissionTenantsRead,
		rbac.PermissionOrgTenantsRead,
		// audit:read — decision 14's compliance-visibility carve-out,
		// same reasoning as governance:read just above (see
		// 20260923150000_audit_read_permission).
		rbac.PermissionAuditRead,
		// license_policy:read — same decision-14 carve-out, see
		// 20260923160500_license_policy_permission.
		rbac.PermissionLicensePolicyRead,
		// network_allowlist:read — same decision-14 carve-out, see
		// 20260927170000_network_allowlist_permission.
		rbac.PermissionNetworkAllowlistRead,
		// workload_identity:read — same decision-14 carve-out, see
		// 20260928190000_workload_identity_permission.
		rbac.PermissionWorkloadIdentityRead,
		rbac.PermissionOCIPull,
		rbac.PermissionHelmRead,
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
		rbac.PermissionOrganizationsRead,
		rbac.PermissionTenantsRead,
		rbac.PermissionOrgTenantsRead,
		rbac.PermissionGovernanceRead,
		rbac.PermissionGovernanceWrite,
		rbac.PermissionSBOMRetry,
		rbac.PermissionProvenanceRead,
		rbac.PermissionProvenanceWrite,
		rbac.PermissionAuditRead,
		// license_policy:read/write — same decision-14 carve-out as
		// governance:read/write above, see
		// 20260923160500_license_policy_permission.
		rbac.PermissionLicensePolicyRead,
		rbac.PermissionLicensePolicyWrite,
		// network_allowlist:read/write — same decision-14 carve-out, see
		// 20260927170000_network_allowlist_permission.
		rbac.PermissionNetworkAllowlistRead,
		rbac.PermissionNetworkAllowlistWrite,
		// workload_identity:read/write — same decision-14 carve-out, see
		// 20260928190000_workload_identity_permission.
		rbac.PermissionWorkloadIdentityRead,
		rbac.PermissionWorkloadIdentityWrite,
	},
}

// The ecosystem pull permissions go to the roles that hold oci:pull
// (admin already has every permission), as 20261005130000_ecosystem_pull_permissions
// grants them. security_manager holds none.
func init() {
	for _, role := range []string{"read_only", "member", "auditor"} {
		catalog[role] = append(catalog[role], rbac.PullPermissions()...)
	}
}

// customRole is a Phase 4 custom role held in memory — the fake-store
// equivalent of a `roles` row plus its `role_permissions` bundle.
type customRole struct {
	role  rbac.Role
	perms map[string]struct{}
}

// Store is a fake rbac.Store backed by catalog for the five system roles
// — every system "role ID" is just the role's name, since this fixture
// never needs the real UUIDs a Postgres-backed rbac.Store assigns — plus
// an in-memory map of Phase 4 custom roles created through CreateRole, so
// a test can exercise a full create-role → assign-it → request-succeeds
// flow (see the RBAC model review's Phase 4 task list,
// item 8) without a real Postgres connection.
type Store struct {
	mu     sync.Mutex
	usage  map[string]rbac.RoleUsage // by role id, see SetUsage
	custom map[string]customRole     // by id
	nextID int
}

// NewStore returns a Store seeded with every built-in system role's real
// permission bundle and no custom roles.
func NewStore() *Store { return &Store{custom: make(map[string]customRole)} }

func (s *Store) GetSystemRoleByName(ctx context.Context, name string) (rbac.Role, error) {
	if _, ok := catalog[name]; !ok {
		return rbac.Role{}, rbac.ErrNotFound
	}
	return rbac.Role{ID: name, Name: name, IsSystem: true}, nil
}

// ResolveRoleForTenant mirrors the Postgres store's precedence: tenantID's
// own custom roles first, falling back to the system roles.
func (s *Store) ResolveRoleForTenant(ctx context.Context, tenantID, name string) (rbac.Role, error) {
	s.mu.Lock()
	for _, cr := range s.custom {
		if cr.role.TenantID != nil && *cr.role.TenantID == tenantID && cr.role.Name == name {
			role := cr.role
			s.mu.Unlock()
			return role, nil
		}
	}
	s.mu.Unlock()
	return s.GetSystemRoleByName(ctx, name)
}

func (s *Store) PermissionsForRole(ctx context.Context, roleID string) (map[string]struct{}, error) {
	if perms, ok := catalog[roleID]; ok {
		out := make(map[string]struct{}, len(perms))
		for _, p := range perms {
			out[string(p)] = struct{}{}
		}
		return out, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cr, ok := s.custom[roleID]; ok {
		out := make(map[string]struct{}, len(cr.perms))
		for k := range cr.perms {
			out[k] = struct{}{}
		}
		return out, nil
	}
	return nil, rbac.ErrNotFound
}

// ListPermissions returns every catalog entry — descriptions here are
// just the key itself (this fixture never needs to match the DB's
// human-readable wording, only completeness — see
// TestCatalog_CoversEveryPermission below).
func (s *Store) ListPermissions(ctx context.Context) ([]rbac.PermissionInfo, error) {
	all := rbac.AllPermissions()
	out := make([]rbac.PermissionInfo, len(all))
	for i, p := range all {
		out[i] = rbac.PermissionInfo{Key: string(p), Description: string(p)}
	}
	return out, nil
}

func (s *Store) ListRoles(ctx context.Context, tenantID string) ([]rbac.Role, error) {
	var out []rbac.Role
	for name := range catalog {
		out = append(out, rbac.Role{ID: name, Name: name, IsSystem: true})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cr := range s.custom {
		if cr.role.TenantID != nil && *cr.role.TenantID == tenantID {
			out = append(out, cr.role)
		}
	}
	return out, nil
}

// SetUsage seeds the member/token counts RoleUsageCounts reports for
// roleID (any tenant: the fixture has no memberships of its own).
func (s *Store) SetUsage(roleID string, u rbac.RoleUsage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.usage == nil {
		s.usage = make(map[string]rbac.RoleUsage)
	}
	s.usage[roleID] = u
}

func (s *Store) RoleUsageCounts(ctx context.Context, tenantID string) (map[string]rbac.RoleUsage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]rbac.RoleUsage, len(s.usage))
	for k, v := range s.usage {
		out[k] = v
	}
	return out, nil
}

func (s *Store) GetRole(ctx context.Context, id string) (rbac.Role, error) {
	if _, ok := catalog[id]; ok {
		return rbac.Role{ID: id, Name: id, IsSystem: true}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cr, ok := s.custom[id]; ok {
		return cr.role, nil
	}
	return rbac.Role{}, rbac.ErrNotFound
}

// CreateRole mirrors the Postgres store's validation: reject a name
// already used by a system role, or an unknown permission key.
func (s *Store) CreateRole(ctx context.Context, tenantID, name, description string, permissionKeys []string) (rbac.Role, error) {
	if isSystemName(name) {
		return rbac.Role{}, rbac.ErrDuplicateName
	}
	perms, err := validatePermissionKeys(permissionKeys)
	if err != nil {
		return rbac.Role{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cr := range s.custom {
		if cr.role.TenantID != nil && *cr.role.TenantID == tenantID && strings.EqualFold(cr.role.Name, name) {
			return rbac.Role{}, rbac.ErrDuplicateName
		}
	}

	s.nextID++
	id := fmt.Sprintf("custom-role-%d", s.nextID)
	now := time.Now()
	role := rbac.Role{
		ID: id, TenantID: &tenantID, Name: name, Description: description,
		IsSystem: false, CreatedAt: now, UpdatedAt: now,
	}
	s.custom[id] = customRole{role: role, perms: perms}
	return role, nil
}

// UpdateRole replaces name, description, and the permission bundle
// wholesale — PUT semantics, matching the Postgres store.
func (s *Store) UpdateRole(ctx context.Context, id, name, description string, permissionKeys []string) (rbac.Role, error) {
	if _, ok := catalog[id]; ok {
		return rbac.Role{}, rbac.ErrImmutable
	}
	perms, err := validatePermissionKeys(permissionKeys)
	if err != nil {
		return rbac.Role{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	cr, ok := s.custom[id]
	if !ok {
		return rbac.Role{}, rbac.ErrNotFound
	}
	if name != cr.role.Name {
		if isSystemName(name) {
			return rbac.Role{}, rbac.ErrDuplicateName
		}
		for otherID, other := range s.custom {
			if otherID != id && other.role.TenantID != nil && cr.role.TenantID != nil &&
				*other.role.TenantID == *cr.role.TenantID && strings.EqualFold(other.role.Name, name) {
				return rbac.Role{}, rbac.ErrDuplicateName
			}
		}
	}

	cr.role.Name = name
	cr.role.Description = description
	cr.role.UpdatedAt = time.Now()
	cr.perms = perms
	s.custom[id] = cr
	return cr.role, nil
}

// DeleteRole refuses a system role (ErrImmutable) — this fixture has no
// notion of a membership/token still holding a custom role_id (ErrRoleInUse
// is a real-Postgres-only case, driven by the role_id FK), so it always
// succeeds for a known custom role.
func (s *Store) DeleteRole(ctx context.Context, id string) error {
	if _, ok := catalog[id]; ok {
		return rbac.ErrImmutable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.custom[id]; !ok {
		return rbac.ErrNotFound
	}
	delete(s.custom, id)
	return nil
}

func isSystemName(name string) bool {
	for n := range catalog {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

// validatePermissionKeys mirrors the Postgres store's
// role_permissions.permission_key FK (every key must be a real catalog
// entry) and its org-scoped rejection (rbac.ErrOrgScopedPermission) —
// every role this store creates is tenant-scoped, same as Postgres.
func validatePermissionKeys(keys []string) (map[string]struct{}, error) {
	out := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		if rbac.IsOrgScoped(k) {
			return nil, rbac.ErrOrgScopedPermission
		}
		valid := false
		for _, p := range rbac.AllPermissions() {
			if string(p) == k {
				valid = true
				break
			}
		}
		if !valid {
			return nil, rbac.ErrInvalidPermissionKey
		}
		out[k] = struct{}{}
	}
	return out, nil
}

var _ rbac.Store = (*Store)(nil)
