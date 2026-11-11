// Package orgaccess holds organization memberships and the fixed permission
// bundle of each organization role. The tenant is the security boundary and
// the organization an administrative layer above it: a tenant role, however
// broad, never grants an org-scoped permission. Only a membership in
// org_memberships does, and only the keys of its role's bundle. No
// membership, no org-scoped permission, whatever the deployment is licensed
// for.
package orgaccess

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

var (
	// ErrNotFound is returned when a user has no membership in the
	// organization.
	ErrNotFound = errors.New("orgaccess: membership not found")
	// ErrLastOwner is returned when a change would leave the organization
	// without an owner.
	ErrLastOwner = errors.New("orgaccess: the organization's last owner cannot be removed or demoted")
	// ErrOwnerExists is returned by GrantFirstOwner once the organization
	// has an owner.
	ErrOwnerExists = errors.New("orgaccess: the organization already has an owner")
	// ErrInvalidRole is returned for a role that is not an OrgRole.
	ErrInvalidRole = errors.New("orgaccess: invalid organization role")
)

// Membership ties a user to an organization-level role. Distinct from a
// tenant membership, which grants a role within one tenant.
type Membership struct {
	UserID         string          `json:"user_id"`
	OrganizationID string          `json:"organization_id"`
	Role           tenancy.OrgRole `json:"role"`
	CreatedAt      time.Time       `json:"created_at"`
} //@name OrgMembership

// Reader looks up one membership. All permission resolution needs.
type Reader interface {
	// GetMembership returns ErrNotFound when userID has no membership in
	// organizationID.
	GetMembership(ctx context.Context, userID, organizationID string) (Membership, error)
}

// Store persists organization memberships. Every write that could leave
// an organization without an owner refuses with ErrLastOwner, serialized
// per organization so concurrent demotions cannot both pass the check.
type Store interface {
	Reader
	ListMemberships(ctx context.Context, organizationID string) ([]Membership, error)
	// GrantOrgRole adds userID to organizationID with role, or changes the
	// role of an existing membership. Demoting the last owner returns
	// ErrLastOwner. previous is "" for a new membership.
	GrantOrgRole(ctx context.Context, userID, organizationID string, role tenancy.OrgRole) (m Membership, previous tenancy.OrgRole, err error)
	// GrantFirstOwner makes userID an owner only while organizationID has
	// no owner at all, otherwise ErrOwnerExists.
	GrantFirstOwner(ctx context.Context, userID, organizationID string) (Membership, error)
	// RemoveMembership deletes userID's membership. ErrNotFound when there
	// is none, ErrLastOwner when it is the organization's only owner.
	RemoveMembership(ctx context.Context, userID, organizationID string) (removed tenancy.OrgRole, err error)
}

// viewerPermissions read the organization's record, tenants, settings and
// entitlements.
var viewerPermissions = []rbac.Permission{
	rbac.PermissionOrganizationsRead,
	rbac.PermissionOrgTenantsRead,
	rbac.PermissionOrgSettingsRead,
	rbac.PermissionEntitlementsRead,
}

// auditorPermissions add every other org-scoped read: memberships, SSO,
// security configuration and views, the audit trail and background jobs.
var auditorPermissions = slices.Concat(viewerPermissions, []rbac.Permission{
	rbac.PermissionOrgMembershipsRead,
	rbac.PermissionSSOConnectionsRead,
	rbac.PermissionNetworkAllowlistRead,
	rbac.PermissionOrgWorkloadIdentityRead,
	rbac.PermissionOrgAuditRead,
	rbac.PermissionOrgJobsRead,
	rbac.PermissionOrgSecurityRead,
})

var (
	extraMu sync.RWMutex
	// extraOrgPermissions are org-scoped keys declared outside the core
	// catalog by a build-tagged package; owner holds them too.
	extraOrgPermissions []rbac.Permission
)

// RegisterOrgPermissions declares org-scoped keys that live outside the
// core catalog, such as a SaaS-only permission. Owner holds them, and they
// are stripped from tenant roles like every catalog org key. Call it from
// an init function.
func RegisterOrgPermissions(keys ...rbac.Permission) {
	extraMu.Lock()
	defer extraMu.Unlock()
	for _, k := range keys {
		if !slices.Contains(extraOrgPermissions, k) {
			extraOrgPermissions = append(extraOrgPermissions, k)
		}
	}
}

func registeredOrgPermissions() []rbac.Permission {
	extraMu.RLock()
	defer extraMu.RUnlock()
	return slices.Clone(extraOrgPermissions)
}

// IsOrgPermission reports whether key is org-scoped: a catalog org key or
// one declared through RegisterOrgPermissions.
func IsOrgPermission(key string) bool {
	return rbac.IsOrgScoped(key) || slices.Contains(registeredOrgPermissions(), rbac.Permission(key))
}

// Permissions returns role's fixed bundle of org-scoped permissions, nil
// for a role that is not an OrgRole. Owner holds every org-scoped key,
// auditor every org-scoped read, viewer the organization's record,
// tenants, settings and entitlements.
func Permissions(role tenancy.OrgRole) []rbac.Permission {
	switch role {
	case tenancy.OrgRoleOwner:
		return slices.Concat(rbac.OrgScopedPermissions(), registeredOrgPermissions())
	case tenancy.OrgRoleAuditor:
		return slices.Clone(auditorPermissions)
	case tenancy.OrgRoleViewer:
		return slices.Clone(viewerPermissions)
	}
	return nil
}

// ValidRole reports whether role is an organization role.
func ValidRole(role tenancy.OrgRole) bool {
	switch role {
	case tenancy.OrgRoleOwner, tenancy.OrgRoleAuditor, tenancy.OrgRoleViewer:
		return true
	}
	return false
}

// Licensed reports whether assigning role needs the advanced RBAC
// entitlement. Owner is available in every build; auditor and viewer are
// not.
func Licensed(role tenancy.OrgRole) bool {
	return role == tenancy.OrgRoleAuditor || role == tenancy.OrgRoleViewer
}
