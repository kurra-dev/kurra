// Package grantor answers whether a user currently holds the permissions of
// a role, from the user's memberships as they stand now. Checking a person
// who is not making a request, such as the admin who wrote a rule that is
// being applied at someone else's login, cannot use the permissions of a
// live session, so this reads them from the user's roles instead.
package grantor

import (
	"context"
	"errors"
	"fmt"

	"github.com/kurra-dev/kurra/internal/rbac"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Roles is the part of rbac.Store that Authority reads.
type Roles interface {
	rbac.PermissionSource
	rbac.SystemRoleSource
}

// Memberships is the part of tenancy.Store that Authority reads.
type Memberships interface {
	GetUser(ctx context.Context, id string) (tenancy.User, error)
	GetTenant(ctx context.Context, id string) (tenancy.Tenant, error)
	GetMembership(ctx context.Context, userID, tenantID string) (tenancy.Membership, error)
	ListTenantsForUserInOrg(ctx context.Context, userID, organizationID string, filter tenancy.TenantListFilter) (tenancy.TenantPage, error)
}

// Scope names where a user's authority is looked for. It is comparable, so
// it can key a cache.
type Scope struct {
	tenantID string
	orgID    string
}

// TenantScope is the user's membership in one tenant.
func TenantScope(tenantID string) Scope { return Scope{tenantID: tenantID} }

// OrgScope is any one live membership of the user in one organization.
func OrgScope(organizationID string) Scope { return Scope{orgID: organizationID} }

// Authority judges what a user holds. It keeps no state: every call reads
// the stores, so a caller that asks about the same (user, role, scope)
// repeatedly, such as once per rule in a login, should cache the answer for
// the length of that operation.
type Authority struct {
	RBAC    Roles
	Tenancy Memberships
}

// Missing returns the permission keys of roleID that the user does not hold
// in scope, sorted, and known=false when the user is not known.
//
// The user is not known when userID is empty or names no user; the answer
// is then nil with no error, and the caller decides what an unattributed
// grant is worth. A user who exists but has no live membership in scope
// holds nothing there, so every permission of roleID is missing.
//
// A membership is live when its tenant is not deleted. The user's
// permissions are those of the role of one membership, never the union of
// several: with OrgScope the membership whose role leaves the fewest keys
// missing is the one reported, and the first of equals in the order of the
// organization's tenants (by name) wins. Holding the system admin role in
// that membership holds every permission, so nothing is missing. Roles are
// resolved by id and may be system or tenant-defined.
func (a Authority) Missing(ctx context.Context, userID, roleID string, scope Scope) (missing []string, known bool, err error) {
	if scope == (Scope{}) || (scope.tenantID != "" && scope.orgID != "") {
		return nil, false, errors.New("grantor: scope names neither or both of a tenant and an organization")
	}
	if userID == "" {
		return nil, false, nil
	}
	if _, err := a.Tenancy.GetUser(ctx, userID); err != nil {
		if errors.Is(err, tenancy.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("grantor: look up user: %w", err)
	}

	heldRoles, err := a.liveRoles(ctx, userID, scope)
	if err != nil {
		return nil, false, err
	}

	var best []string
	haveBest := false
	for _, heldRole := range heldRoles {
		admin, err := rbac.HoldsSystemRole(ctx, a.RBAC, string(tenancy.RoleAdmin), heldRole)
		if err != nil {
			return nil, false, fmt.Errorf("grantor: check system admin role: %w", err)
		}
		if admin {
			return nil, true, nil
		}
		held, err := a.RBAC.PermissionsForRole(ctx, heldRole)
		if err != nil {
			return nil, false, fmt.Errorf("grantor: permissions of held role: %w", err)
		}
		m, err := rbac.MissingFrom(ctx, a.RBAC, held, false, roleID)
		if err != nil {
			return nil, false, fmt.Errorf("grantor: permissions of role: %w", err)
		}
		if !haveBest || len(m) < len(best) {
			best, haveBest = m, true
		}
		if len(best) == 0 {
			return nil, true, nil
		}
	}
	if haveBest {
		return best, true, nil
	}

	m, err := rbac.MissingFrom(ctx, a.RBAC, nil, false, roleID)
	if err != nil {
		return nil, false, fmt.Errorf("grantor: permissions of role: %w", err)
	}
	return m, true, nil
}

// liveRoles returns the distinct role ids of the user's live memberships in
// scope, in tenant order.
func (a Authority) liveRoles(ctx context.Context, userID string, scope Scope) ([]string, error) {
	var tenantIDs []string
	if scope.tenantID != "" {
		if _, err := a.Tenancy.GetTenant(ctx, scope.tenantID); err != nil {
			if errors.Is(err, tenancy.ErrNotFound) {
				return nil, nil
			}
			return nil, fmt.Errorf("grantor: look up tenant: %w", err)
		}
		tenantIDs = []string{scope.tenantID}
	} else {
		var filter tenancy.TenantListFilter
		for {
			page, err := a.Tenancy.ListTenantsForUserInOrg(ctx, userID, scope.orgID, filter)
			if err != nil {
				return nil, fmt.Errorf("grantor: list tenants: %w", err)
			}
			for _, t := range page.Records {
				tenantIDs = append(tenantIDs, t.ID)
			}
			if !page.HasMore || page.NextCursor == "" {
				break
			}
			filter.Cursor = page.NextCursor
		}
	}

	var roles []string
	seen := map[string]bool{}
	for _, tid := range tenantIDs {
		m, err := a.Tenancy.GetMembership(ctx, userID, tid)
		if errors.Is(err, tenancy.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("grantor: look up membership: %w", err)
		}
		if m.RoleID == "" || seen[m.RoleID] {
			continue
		}
		seen[m.RoleID] = true
		roles = append(roles, m.RoleID)
	}
	return roles, nil
}
