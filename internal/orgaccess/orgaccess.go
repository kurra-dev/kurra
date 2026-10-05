// Package orgaccess holds organization memberships and the check every
// org-scoped route applies. The tenant is the security boundary and the
// organization an administrative layer above it: a tenant role, however
// broad, never grants an org-level action. Only a membership in
// org_memberships does, at a rank of at least the action's minimum
// (owner > auditor > viewer). The check fails closed: no membership, no
// access, whatever the deployment is licensed for.
package orgaccess

import (
	"context"
	"errors"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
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

// Reader looks up one membership. All the Checker needs.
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

// rank orders the organization roles. An owner can do everything an
// auditor can, an auditor everything a viewer can.
var rank = map[tenancy.OrgRole]int{
	tenancy.OrgRoleViewer:  1,
	tenancy.OrgRoleAuditor: 2,
	tenancy.OrgRoleOwner:   3,
}

// ValidRole reports whether role is an organization role.
func ValidRole(role tenancy.OrgRole) bool {
	_, ok := rank[role]
	return ok
}

// AtLeast reports whether have meets min. An unknown role on either side
// never does.
func AtLeast(have, min tenancy.OrgRole) bool {
	h, okHave := rank[have]
	m, okMin := rank[min]
	return okHave && okMin && h >= m
}

// Licensed reports whether assigning role needs the advanced RBAC
// entitlement. Owner is available in every build; auditor and viewer are
// not.
func Licensed(role tenancy.OrgRole) bool {
	return role == tenancy.OrgRoleAuditor || role == tenancy.OrgRoleViewer
}

// Checker implements internal/api's OrgAccessChecker against a Reader.
type Checker struct {
	Store Reader
}

// CanActOnOrg reports whether principal holds a membership in
// organizationID of at least min. A principal of another organization,
// or one with no user (the bootstrap token, a workload identity token),
// never does.
func (c *Checker) CanActOnOrg(ctx context.Context, principal auth.Principal, organizationID string, min tenancy.OrgRole) (bool, error) {
	if c == nil || c.Store == nil {
		return false, errors.New("orgaccess: no membership store")
	}
	if principal.UserID == "" || organizationID == "" || principal.OrganizationID != organizationID {
		return false, nil
	}
	m, err := c.Store.GetMembership(ctx, principal.UserID, organizationID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return AtLeast(m.Role, min), nil
}
