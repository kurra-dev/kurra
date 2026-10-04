package tenancy

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrLastAdmin is returned when a role change or removal would leave the
// tenant without a holder of the system admin role.
var ErrLastAdmin = errors.New("tenancy: change would leave the tenant without an admin")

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
// the new role does not grant.
type RoleChange struct {
	Membership    Membership
	PreviousRole  Role
	Changed       bool
	TokensRevoked int
}

// MemberRemoval is RemoveMember's outcome: what was revoked with the
// membership, and whether the now-orphaned user row was deleted.
type MemberRemoval struct {
	SessionsRevoked int
	TokensRevoked   int
	UserDeleted     bool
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

	// CountSeats counts the organization's seats in use: distinct members
	// across its live tenants, and live (unconsumed, unexpired) invites.
	CountSeats(ctx context.Context, organizationID string) (members, invites int, err error)

	// CreateInviteWithinLimit is CreateInvite that refuses with
	// *SeatLimitError when members plus live invites already reach
	// maxMembers (0 = unlimited), serialized per organization.
	CreateInviteWithinLimit(ctx context.Context, organizationID, tenantID, githubLogin string, role Role, invitedBy string, maxMembers int) (Invite, error)
}
