// Package rbactest is a fake, in-memory rbac.Store for tests — mirrors
// the seeded system roles exactly (internal/db's
// TestRBACFixtureBundlesMatchSeededRoles compares them), so a test wiring api.NewPermissionResolver(rbactest.NewStore())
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
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// catalog mirrors the five seeded system-role bundles. Built from
// rbac.Permission constants, not raw strings, so a rename of a constant
// here is a compile error, not a silent drift from the real catalog.
var catalog = map[string][]rbac.Permission{
	// admin: every permission.
	"admin": rbac.AllPermissions(),

	// reader: pulls from every registry and sees what the tenant holds,
	// but not its configuration, people or tokens.
	"reader": slices.Concat(contentRead, rbac.PullPermissions(), []rbac.Permission{
		rbac.PermissionTokensSelf,
		rbac.PermissionOrganizationsRead,
		rbac.PermissionOrgTenantsRead,
		rbac.PermissionOrgSettingsRead,
		rbac.PermissionEntitlementsRead,
	}),

	// publisher: reader plus publishing to every ecosystem; never delete.
	"publisher": slices.Concat(contentRead, rbac.PullPermissions(), rbac.PublishPermissions(), []rbac.Permission{
		rbac.PermissionTokensSelf,
		rbac.PermissionOrganizationsRead,
		rbac.PermissionOrgTenantsRead,
		rbac.PermissionOrgSettingsRead,
		rbac.PermissionEntitlementsRead,
	}),

	// auditor: reads every compliance-relevant surface, including the
	// tenant's people, tokens, roles and credentials metadata; pulls
	// nothing and changes nothing.
	"auditor": slices.Concat(contentRead, complianceRead, []rbac.Permission{
		rbac.PermissionUsersRead,
		rbac.PermissionTokensRead,
		rbac.PermissionRolesRead,
		rbac.PermissionCredentialsRead,
		rbac.PermissionBucketRead,
		rbac.PermissionOrganizationsRead,
		rbac.PermissionOrgTenantsRead,
		rbac.PermissionNetworkAllowlistRead,
		rbac.PermissionWorkloadIdentityRead,
	}),

	// security_manager: owns governance, SBOM, provenance and license
	// policy; pulls nothing and sees no people, tokens or credentials.
	"security_manager": slices.Concat(contentRead, complianceRead, []rbac.Permission{
		rbac.PermissionGovernanceWrite,
		rbac.PermissionSBOMRetry,
		rbac.PermissionProvenanceWrite,
		rbac.PermissionLicensePolicyWrite,
		rbac.PermissionOrganizationsRead,
		rbac.PermissionOrgTenantsRead,
		rbac.PermissionOrgSettingsRead,
		rbac.PermissionEntitlementsRead,
		rbac.PermissionNetworkAllowlistRead,
		rbac.PermissionWorkloadIdentityRead,
	}),
}

// contentRead is what every non-admin system role may see of a tenant's
// registries and their content.
var contentRead = []rbac.Permission{
	rbac.PermissionRegistriesRead,
	rbac.PermissionArtifactsRead,
	rbac.PermissionOCIImagesRead,
	rbac.PermissionSBOMRead,
	rbac.PermissionProvenanceRead,
	rbac.PermissionTenantsRead,
}

// complianceRead is the read access auditor and security_manager share.
var complianceRead = []rbac.Permission{
	rbac.PermissionSettingsRead,
	rbac.PermissionUsageRead,
	rbac.PermissionGovernanceRead,
	rbac.PermissionLicensePolicyRead,
	rbac.PermissionAuditRead,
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
	all := rbac.Catalog()
	out := make([]rbac.PermissionInfo, len(all))
	for i, e := range all {
		out[i] = rbac.NewPermissionInfo(string(e.Key), string(e.Key), e.Class, e.Scope)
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
		if _, ok := rbac.Lookup(k); !ok {
			return nil, rbac.ErrInvalidPermissionKey
		}
		out[k] = struct{}{}
	}
	return out, nil
}

var _ rbac.Store = (*Store)(nil)
