package tenancy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/entitlement"
)

// EffectiveMaxMembers is the organization's seat limit: the license's when
// it sets one, else unlimited (0). ent may be nil.
func EffectiveMaxMembers(ctx context.Context, ent entitlement.Checker, organizationID string) (int, error) {
	if ent == nil {
		return 0, nil
	}
	limits, err := ent.LimitsFor(ctx, organizationID)
	if err != nil {
		return 0, err
	}
	return limits.MaxMembers, nil
}

// AddMemberWithinLimit finds or creates the organization's user for
// p.Email and grants p.Role in the tenant, refusing with *SeatLimitError
// past the organization's seat limit (p.MaxMembers is filled in from
// EffectiveMaxMembers). A store without MemberStore (a test double) gets
// the plain create-and-grant with no limit.
func AddMemberWithinLimit(ctx context.Context, store Store, ent entitlement.Checker, p AddMemberParams) (User, error) {
	if strings.TrimSpace(p.Email) == "" {
		return User{}, ErrEmailRequired
	}
	ms, ok := store.(MemberStore)
	if !ok {
		user, err := store.GetUserByEmail(ctx, p.OrganizationID, p.Email)
		if errors.Is(err, ErrNotFound) {
			user, err = store.CreateUser(ctx, p.OrganizationID, p.Email)
		}
		if err != nil {
			return User{}, err
		}
		if _, err := store.AddMembership(ctx, user.ID, p.TenantID, p.Role); err != nil {
			return User{}, err
		}
		return user, nil
	}
	limit, err := EffectiveMaxMembers(ctx, ent, p.OrganizationID)
	if err != nil {
		return User{}, err
	}
	p.MaxMembers = limit
	return ms.AddMember(ctx, p)
}

// ErrLastAdmin is returned when a role change or removal would leave the
// tenant without a holder of the system admin role.
var ErrLastAdmin = errors.New("tenancy: change would leave the tenant without an admin")

// TokenRevoker revokes every API token a user created, in every tenant.
type TokenRevoker interface {
	RevokeTokensOfUser(ctx context.Context, userID string) (int, error)
}

// ErrLastOrgTenant is returned when a removal would take the last live tenant
// membership of a user who holds an organization role.
var ErrLastOrgTenant = errors.New("tenancy: removal would leave an organization member without a tenant")

// ErrEmailRequired is returned when a user would be created or matched by an
// empty email. Users are unique per (organization, email), so an empty one
// would join every email-less person of the organization into one user.
var ErrEmailRequired = errors.New("tenancy: an email address is required")

// ErrMemberExists is returned by AddMember when the email already has a
// membership in the tenant.
var ErrMemberExists = errors.New("tenancy: already a member of this tenant")

// SeatLimitError is returned when adding a member or an invite would pass
// the organization's seat limit. Limit is the cap, Used the seats taken
// (members plus live invites).
type SeatLimitError struct {
	Limit int
	Used  int
}

func (e *SeatLimitError) Error() string {
	return fmt.Sprintf("tenancy: organization is at its member limit (%d of %d)", e.Used, e.Limit)
}

// ActiveWindow is how recent activity must be for ActivityActive30d.
const ActiveWindow = 30 * 24 * time.Hour

// Activity buckets a member list can be filtered on, derived from
// LastActiveAt.
const (
	ActivityActive30d = "active_30d" // active within ActiveWindow
	ActivityInactive  = "inactive"   // active before ActiveWindow
	ActivityNever     = "never"      // no session or token activity at all
)

// MemberActivities is the full vocabulary, for validation.
var MemberActivities = []string{ActivityActive30d, ActivityInactive, ActivityNever}

// Sort keys of a member list.
const (
	MemberSortEmail      = "email"
	MemberSortRole       = "role"
	MemberSortCreatedAt  = "created_at"
	MemberSortLastActive = "last_active_at"
)

// MemberSorts is the full vocabulary, for validation.
var MemberSorts = []string{MemberSortEmail, MemberSortRole, MemberSortCreatedAt, MemberSortLastActive}

// Sort directions.
const (
	SortAsc  = "asc"
	SortDesc = "desc"
)

// Member status values, derived from what the data records.
const (
	// MemberStatusActive: the member has signed in (a linked sign-in
	// identity or a session) or has used an API token.
	MemberStatusActive = "active"
	// MemberStatusPending: a membership exists but nothing shows the
	// person ever signed in or used a credential.
	MemberStatusPending = "pending"
)

// Member is one tenant member with the figures the members list shows.
type Member struct {
	User
	Role   Role
	RoleID string
	// LastActiveAt is the later of the latest session activity and the
	// latest API-token use in this tenant; nil when neither ever happened.
	LastActiveAt *time.Time
	// LastLoginAt is when the member's most recent session in this tenant
	// was created.
	LastLoginAt *time.Time
	// SessionCount is the member's live (unrevoked, unexpired) sessions in
	// this tenant. TokenCount is their live API tokens in this tenant.
	SessionCount int
	TokenCount   int
	// AuthProviders names the sign-in providers linked to the member
	// ("github", "sso"), sorted.
	AuthProviders []string
	// DisplayName and Login come from a linked sign-in identity, when one
	// exists.
	DisplayName string
	Login       string
	Status      string
}

// MemberListFilter narrows and orders ListMembers. Roles are role names.
// Sort defaults to MemberSortCreatedAt ascending (the order the list has
// always had); Dir defaults to ascending, except for MemberSortLastActive
// (descending). All lifts the page size to AllCap when neither a limit
// nor a cursor was requested.
type MemberListFilter struct {
	Q        string
	Roles    []string
	Activity []string
	Sort     string
	Dir      string
	Cursor   string
	Limit    int
	All      bool
}

// MembersAllCap bounds an unpaged member list.
const MembersAllCap = 1000

// MemberPage is one page of ListMembers. Total counts every member
// matching the filters, whatever the page.
type MemberPage struct {
	Records    []Member
	NextCursor string
	HasMore    bool
	Total      int
}

// AddMemberParams is AddMember's input. MaxMembers is the seat limit
// (0 = unlimited).
type AddMemberParams struct {
	OrganizationID string
	TenantID       string
	Email          string
	Role           Role
	MaxMembers     int
}

// RoleChange is ChangeMemberRole's outcome. TokensRevoked counts the
// member's tokens in the tenant revoked because they carried permissions
// the new role does not grant. InvitesRevoked counts the pending invites
// the member issued in the tenant that were withdrawn because their role
// carries permissions the new role does not grant.
type RoleChange struct {
	Membership     Membership
	PreviousRole   Role
	Changed        bool
	TokensRevoked  int
	InvitesRevoked int
}

// MemberRemoval is RemoveMember's outcome: what was revoked with the
// membership, and whether the now-orphaned user row was deleted.
// InvitesRevoked counts the pending invites the member issued in the
// tenant, all withdrawn with the membership.
type MemberRemoval struct {
	SessionsRevoked int
	TokensRevoked   int
	InvitesRevoked  int
	UserDeleted     bool
}

// MemberCounter is an optional extension of MemberStore: how many members a
// tenant has, without the activity, session and token figures a list computes.
// Callers type-assert, and show no count when a store does not provide it.
type MemberCounter interface {
	CountMembers(ctx context.Context, tenantID string) (int, error)
}

// MemberStore is the member-management surface the users API needs beyond
// Store. It is a separate interface so Store's other implementations
// (test doubles) are unaffected; callers type-assert and fall back to the
// plain Store methods when a store does not provide it. The Postgres store
// implements it.
type MemberStore interface {
	// ListMembers lists tenantID's members with their activity, session
	// and token figures in one query: filtered, sorted and keyset-paged
	// per filter. A cursor is only valid for the sort and direction it
	// was issued for (pagination.ErrInvalidCursor otherwise).
	ListMembers(ctx context.Context, tenantID string, filter MemberListFilter) (MemberPage, error)

	// AddMember finds or creates the organization's user for the email and
	// grants role in the tenant, in one transaction serialized per
	// organization. ErrMemberExists when the email already has a
	// membership in the tenant; *SeatLimitError when it would take a seat
	// past MaxMembers (a person already a member of another tenant of the
	// organization takes no new seat).
	AddMember(ctx context.Context, p AddMemberParams) (User, error)

	// ChangeMemberRole sets userID's role in tenantID. ErrNotFound when
	// userID is not a member; ErrLastAdmin when the change would leave the
	// tenant with no admin (checked under a row lock, so concurrent
	// demotions cannot both succeed). When the role actually changes, the
	// member's tokens in the tenant that carry permissions the new role
	// lacks are revoked in the same transaction.
	ChangeMemberRole(ctx context.Context, tenantID, userID string, role Role) (RoleChange, error)

	// RemoveMember deletes userID's membership in tenantID and, in the
	// same transaction, revokes their sessions and API tokens in that
	// tenant (nothing in other tenants). ErrNotFound when userID is not a
	// member; ErrLastAdmin as ChangeMemberRole. The user row is deleted
	// when this was their last membership in the organization.
	RemoveMember(ctx context.Context, tenantID, userID string) (MemberRemoval, error)

	// RemoveMemberKeepingOrgRoles is RemoveMember, refusing with
	// ErrLastOrgTenant, inside the same transaction, to take the last live
	// tenant membership of a user who holds an organization role: without
	// one, none of their sessions or tokens verify.
	RemoveMemberKeepingOrgRoles(ctx context.Context, tenantID, userID string) (MemberRemoval, error)

	// CountSeats counts the organization's seats in use: distinct members
	// across its live tenants, and live (unconsumed, unexpired) invites.
	CountSeats(ctx context.Context, organizationID string) (members, invites int, err error)

	// CreateInviteWithinLimit is CreateInvite that refuses with
	// *SeatLimitError when members plus live invites already reach
	// maxMembers (0 = unlimited), serialized per organization.
	CreateInviteWithinLimit(ctx context.Context, organizationID, tenantID, githubLogin string, role Role, invitedBy string, maxMembers int, opts ...InviteOption) (Invite, error)
}

// PendingInviteLister lists every live invite a GitHub login holds, across
// tenants and organizations: what a signed-in member is offered to join
// further tenants. A separate interface, like MemberStore, so a Store
// without it only loses that offer.
type PendingInviteLister interface {
	// ListPendingInvitesByLogin returns the live (unconsumed, unexpired)
	// invites for githubLogin (case-insensitive), oldest first, with
	// InvitedByEmail filled in when known. Empty, nil when there are none.
	ListPendingInvitesByLogin(ctx context.Context, githubLogin string) ([]Invite, error)
}

// InviteRestorer undoes ConsumeInvite. An accept consumes its invite before
// joining, so a join that then fails hands the invite back rather than
// burning it. A separate interface, like MemberStore: a Store without it
// leaves such an invite consumed.
type InviteRestorer interface {
	// RestoreInvite makes a consumed invite pending again. Returns
	// ErrNotFound if inviteID doesn't exist or isn't consumed.
	RestoreInvite(ctx context.Context, inviteID string) error
}
