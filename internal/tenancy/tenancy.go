// Package tenancy is the multi-tenant data model: tenants, users, and
// memberships/roles. Shared-schema multi-tenancy — see
// the architecture doc.
package tenancy

import (
	"context"
	"errors"
	"maps"
	"time"

	"github.com/kurra-dev/kurra/internal/org"
	"github.com/kurra-dev/kurra/internal/settings"
)

// ErrNotFound is returned by Store lookups when the requested row doesn't
// exist.
var ErrNotFound = errors.New("tenancy: not found")

// ErrInviteAlreadyPending is returned by CreateInvite when tenantID
// already has a live (unconsumed) pending invite for the same GitHub
// login — see pending_invites_tenant_login_pending_idx.
var ErrInviteAlreadyPending = errors.New("tenancy: invite already pending for this github login")

// DefaultInviteExpiry is how long a pending invite (CreateInvite) stays
// live before FindPendingInviteByLogin stops matching it. No
// interactive step to survive (contrast githubauth's 15-minute
// onboarding token), so this is long enough that "invite someone, they
// get to it Monday" isn't a problem, short enough that a stale invite
// for someone who never joined doesn't linger indefinitely.
const DefaultInviteExpiry = 14 * 24 * time.Hour

// Role names a membership/token's role — one of the five system roles
// internal/rbac's migrations seed, or a tenant's custom role name. A
// display/lookup name only: enforcement is entirely via the resolved
// permission set internal/api's RequirePermission/RequireAdminPermission/
// HasPermission check, not a comparison against this value or any rank
// derived from it (role_id, not this name, is what resolution keys off).
// Used for the admin API's create/role-change request field, the `/me`
// response, and audit logging.
type Role string //@name TenantRole

const (
	RoleAdmin Role = "admin"
	// RoleSecurityManager is a tenant's risk-decision owner (artifact
	// governance, SBOM, provenance and license policy, block
	// review/approval), distinct from its infrastructure owner (upstreams,
	// credentials, tokens — RoleAdmin). It pulls nothing and cannot see
	// users, tokens or credentials.
	RoleSecurityManager Role = "security_manager"
	// RolePublisher pulls from and publishes to every registry of the
	// tenant, and mints its own personal tokens. It never deletes.
	RolePublisher Role = "publisher"
	// RoleReader pulls from every registry of the tenant and mints its own
	// personal tokens. The default role of a new member.
	RoleReader Role = "reader"
	// RoleAuditor reads every compliance-relevant surface (settings,
	// usage, governance, audit, people, tokens, roles) but pulls nothing
	// and changes nothing.
	RoleAuditor Role = "auditor"
)

// OrgRole is an organization-scoped role, distinct from Role: no tenant
// role implies one. Held through an organization membership; it is the
// only source of org-scoped permissions (see internal/orgaccess.Permissions
// for each role's fixed bundle).
type OrgRole string //@name OrgRole

const (
	// OrgRoleOwner holds every org-scoped permission. Every organization
	// has at least one.
	OrgRoleOwner OrgRole = "owner"
	// OrgRoleAuditor reads every org-scoped surface, including memberships,
	// SSO, security configuration and the audit trail, and changes nothing.
	// Assigning it needs the advanced RBAC entitlement.
	OrgRoleAuditor OrgRole = "auditor"
	// OrgRoleViewer reads the organization's record, tenants, settings and
	// entitlements. Assigning it needs the advanced RBAC entitlement.
	OrgRoleViewer OrgRole = "viewer"
)

// TenantLimits are the ceilings a tenant write must fit. A zero field is
// unlimited.
type TenantLimits struct {
	// Organization is the live tenants one organization may hold.
	Organization int
	// Deployment is the live tenants the whole deployment may hold, across
	// organizations.
	Deployment int
}

// NewOrganization describes an organization created with its first tenant
// and, when OwnerEmail is set, its first owner.
type NewOrganization struct {
	Name       string
	TenantName string
	TenantSlug string
	// MaxDeploymentTenants refuses the organization with *planlimit.Error
	// when the deployment already holds that many live tenants (0 =
	// unlimited).
	MaxDeploymentTenants int
	// OwnerEmail names the creating user, who becomes the tenant's admin
	// and the organization's owner. Empty only for the server's own
	// first-start bootstrap, which has no human yet.
	OwnerEmail string
}

// ProvisionedOrganization is what ProvisionOrganization created. Owner is
// zero when no OwnerEmail was given.
type ProvisionedOrganization struct {
	Organization org.Organization
	Tenant       Tenant
	Owner        User
}

// OrganizationProvisioner creates an organization, its first tenant and
// its owner in one transaction, so no organization is ever committed
// without the owner its creator asked for.
type OrganizationProvisioner interface {
	ProvisionOrganization(ctx context.Context, p NewOrganization) (ProvisionedOrganization, error)
}

// OwnerClaimer hands an organization with no owner to its first person.
type OwnerClaimer interface {
	// ClaimOrganizationOwner makes email's user the owner of tenantID's
	// organization and an admin of tenantID, creating the user if needed.
	// claimed is false, and nothing changes, when the organization already
	// has an owner with a different email.
	ClaimOrganizationOwner(ctx context.Context, tenantID, email string) (user User, claimed bool, err error)
}

// Tenant is a business unit/function within an Organization (see
// internal/org) — the isolation boundary for artifacts, tokens, and
// usage, but no longer the top-level billing entity that was before
// Organization existed.
type Tenant struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organization_id"`
	Name           string `json:"name"`
	Slug           string `json:"slug"`
	// Settings is present in a response only when the caller may read settings.
	Settings  map[string]any `json:"settings,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
} //@name Tenant

// User attributes API tokens to a person — provisioned either directly
// via the admin API or by a login flow (internal/githubauth's "Sign in
// with GitHub", enterprise/sso's SAML/OIDC), neither of which keeps a
// server-side session: a login just mints an ordinary auth.Token, same
// as the admin API does. Scoped to an Organization, not a Tenant: one
// User row is shared by every tenant within that organization the person
// has a Membership in, via AddMembership — a person in two different
// organizations gets two entirely unrelated User rows (see CreateUser).
type User struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"organization_id"`
	Email          string    `json:"email"`
	CreatedAt      time.Time `json:"created_at"`
} //@name User

// Membership is a user's role within a tenant.
type Membership struct {
	UserID   string `json:"user_id"`
	TenantID string `json:"tenant_id"`
	// Role is a system role's name or a custom role's.
	Role Role `json:"role" swaggertype:"string"`
	// RoleID is the resolved roles.id backing Role — an internal wiring
	// detail (never serialized: session stores need it to populate
	// auth.Principal.RoleID for permission resolution), not part of this
	// type's wire shape.
	RoleID    string    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
} //@name TenantMembership

// Invite pre-authorizes a GitHub login for tenant membership before that
// person has ever signed in. A matching live invite is offered on that
// login's onboarding screen and consumed only when the person explicitly
// accepts it (internal/githubauth's AcceptInvite). Scoped to one tenant +
// one role, matching Membership's own shape (an org with multiple
// tenants needs one invite per tenant, same as AddMembership does).
type Invite struct {
	ID          string `json:"id"`
	TenantID    string `json:"tenant_id"`
	GitHubLogin string `json:"github_login"`
	// GitHubUserID is GitHub's numeric id of the account the login named when
	// the invite was made. The invite is accepted by that account, not by
	// whoever holds the login later; empty for an invite made before it was
	// recorded, which no one can accept.
	GitHubUserID string `json:"github_user_id,omitempty"`
	// Role is a system role's name or a custom role's.
	Role Role `json:"role" swaggertype:"string"`
	// RoleID is the resolved roles.id backing Role — same internal
	// wiring detail as Membership.RoleID, never serialized.
	RoleID     string     `json:"-"`
	InvitedBy  string     `json:"invited_by,omitempty"` // user id; "" if the inviter was later deleted
	ExpiresAt  time.Time  `json:"expires_at"`
	ConsumedAt *time.Time `json:"consumed_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	// InvitedByEmail is the inviter's email, absent when the inviter was
	// later deleted or is unknown.
	InvitedByEmail string `json:"invited_by_email,omitempty"`
	// Expired reports whether ExpiresAt has passed, computed when the
	// invite is read. An expired invite can no longer be used to sign in
	// but is still listed so it can be revoked.
	Expired bool `json:"expired"`
} //@name Invite

// InviteOption adjusts a new invite.
type InviteOption func(*InviteSpec)

// InviteSpec is what InviteOptions set; a Store reads it when it inserts the
// invite.
type InviteSpec struct {
	GitHubUserID string
}

// WithGitHubUserID records the numeric GitHub id the invited login resolved
// to, which is what the invite is later matched on.
func WithGitHubUserID(id string) InviteOption {
	return func(s *InviteSpec) { s.GitHubUserID = id }
}

// NewInviteSpec applies opts.
func NewInviteSpec(opts []InviteOption) InviteSpec {
	var s InviteSpec
	for _, o := range opts {
		o(&s)
	}
	return s
}

// TenantListFilter narrows ListTenantsForOrg/ListSwitchableTenants's
// results. Limit <= 0 means the default page size
// (internal/pagination.DefaultLimit).
type TenantListFilter struct {
	Cursor string
	Limit  int
}

// TenantPage is one page of ListTenantsForOrg/ListSwitchableTenants's
// results.
type TenantPage struct {
	Records    []Tenant
	NextCursor string
	HasMore    bool
}

// OrganizationListFilter narrows ListOrganizationsForUser's results —
// same shape/reasoning as TenantListFilter.
type OrganizationListFilter struct {
	Cursor string
	Limit  int
}

// OrganizationPage is one page of ListOrganizationsForUser's results.
type OrganizationPage struct {
	Records    []org.Organization
	NextCursor string
	HasMore    bool
}

// UserListFilter narrows ListUsers's results — same shape/reasoning as
// TenantListFilter.
type UserListFilter struct {
	Cursor string
	Limit  int
}

// OrgMember is one distinct person (grouped by email) with a User row in
// at least one of an organization's live tenants — see
// Store.ListOrgMembers. Backs the web console's "add an existing org
// member" picker: an org admin granting a new tenant's access to
// someone they already recognize from another tenant, without needing
// to know that person's email by heart.
type OrgMember struct {
	Email   string            `json:"email"`
	Tenants []OrgMemberTenant `json:"tenants"`
} //@name OrgMember

// OrgMemberTenant is one (tenant, role) pair an OrgMember already holds.
// UserID is the same value across every OrgMemberTenant for one
// OrgMember — a User row is organization-scoped, not tenant-scoped (see
// User's doc). Role is "" for a User row created but never assigned one —
// same convention as tenantUserResponse/ListUsers.
type OrgMemberTenant struct {
	TenantID   string `json:"tenant_id"`
	TenantName string `json:"tenant_name"`
	UserID     string `json:"user_id"`
	Role       Role   `json:"role,omitempty" swaggertype:"string"`
} //@name OrgMemberTenant

// UserPage is one page of ListUsers's results. Roles maps each record's
// user ID to the role it holds in the listed tenant.
type UserPage struct {
	Records    []User
	Roles      map[string]Role
	NextCursor string
	HasMore    bool
}

// Store persists tenants, users, and memberships.
type Store interface {
	// CreateTenant applies no plan limit: it is for bootstrap, seeding and
	// tests. Request handlers use CreateTenantWithinLimit.
	CreateTenant(ctx context.Context, organizationID, name, slug string) (Tenant, error)
	// CreateTenantWithinLimit is CreateTenant that refuses with
	// *planlimit.Error when it would pass either ceiling of limits,
	// serialised per organization and per deployment. It returns
	// planlimit.ErrBusy when a lock stays contended.
	CreateTenantWithinLimit(ctx context.Context, organizationID, name, slug string, limits TenantLimits) (Tenant, error)
	GetTenant(ctx context.Context, id string) (Tenant, error)
	// GetTenantBySlug looks up a Tenant by its (globally unique) slug
	// rather than its generated id — used by internal/app/github_auth.go to
	// find the tenant bootstrap() seeds (always slug "default") for GitHub
	// join rules when no KURRA_GITHUB_DEFAULT_TENANT_ID is configured.
	GetTenantBySlug(ctx context.Context, slug string) (Tenant, error)
	// CountTenants is a deployment-wide count — used for bootstrap
	// idempotency, and by internal/app/github_auth.go to confirm "exactly
	// one tenant exists" before using it as the GitHub join tenant.
	CountTenants(ctx context.Context) (int, error)
	// CountTenantsForOrg counts tenants belonging to organizationID,
	// distinct from CountTenants' deployment-wide count — backs
	// Organization.MaxTenants enforcement.
	CountTenantsForOrg(ctx context.Context, organizationID string) (int, error)
	// ListTenantsForOrg returns every live tenant belonging to
	// organizationID, keyset-paginated ordered by name (see
	// TenantListFilter) — backs the web console's org-scoped tenant
	// management screen. Unlike ListSwitchableTenants, this is not
	// filtered by any caller identity: the handler calling this is
	// expected to have already checked the caller's org-scoped permission.
	ListTenantsForOrg(ctx context.Context, organizationID string, filter TenantListFilter) (TenantPage, error)
	SetTenantSettings(ctx context.Context, id string, settings map[string]any) error
	// UpdateTenant renames id. Slug is immutable post-creation, same
	// reasoning as org.Store.UpdateOrganization's.
	UpdateTenant(ctx context.Context, id, name string) (Tenant, error)
	// DeleteTenant soft-deletes id. There is no
	// further cascade modeled here: users, memberships, tokens,
	// upstreams, credentials, artifacts, etc. all stay live rows — every
	// one of them is looked up through tenant_id, so gating access at
	// the tenant boundary (see internal/auth and internal/session's
	// deleted_at-filtered joins) already fully hides them. Returns
	// ErrNotFound if id doesn't exist or is already deleted.
	DeleteTenant(ctx context.Context, id string) error
	// ListOrganizationsForUser returns, keyset-paginated ordered by name,
	// every live organization userID belongs to via a live tenant
	// membership — backs the member-scoped "list my organizations" API
	// and the web console's org/tenant switcher. userID == "" (an
	// unattributed bearer token has no membership set to enumerate)
	// returns an empty OrganizationPage, nil; callers fall back to the
	// token's own organization.
	ListOrganizationsForUser(ctx context.Context, userID string, filter OrganizationListFilter) (OrganizationPage, error)
	// ListTenantsForUserInOrg returns every live tenant within
	// organizationID where userID has a live membership, keyset-paginated
	// ordered by name — backs the "select organization" sign-in step
	// (internal/api's select-organization endpoint) once an identity
	// belonging to more than one organization picks which one to enter.
	// A user's membership can in principle span more than one tenant
	// within the chosen org; the caller signs into any one of the
	// results — the existing org/tenant switcher already covers moving
	// between the rest (same reasoning as ListSwitchableTenants above).
	ListTenantsForUserInOrg(ctx context.Context, userID, organizationID string, filter TenantListFilter) (TenantPage, error)
	// ListOrgMembers returns every distinct person (by email) with a User
	// row in any of organizationID's live tenants, grouped with every
	// (tenant, role) pair they already hold there — see OrgMember's doc.
	// Ordered by email, then tenant name. An org's total headcount is
	// small enough this isn't paginated, same posture as ListInvites.
	ListOrgMembers(ctx context.Context, organizationID string) ([]OrgMember, error)

	// CreateUser creates a new User scoped to organizationID — one row per
	// (organizationID, email) pair (see GetUserByEmail), reused across
	// every tenant within that organization via AddMembership. Callers
	// that only have a tenantID in hand (e.g. a bare invite/default-tenant
	// provisioning path) must resolve its Tenant.OrganizationID first.
	CreateUser(ctx context.Context, organizationID, email string) (User, error)
	// GetUser looks up a previously-created User by ID.
	GetUser(ctx context.Context, id string) (User, error)
	// GetUserByEmail is CreateUser's (organization_id, email) uniqueness
	// constraint read in reverse — used by createTenantSessionHandler to
	// find whether the calling principal's own email also has an account
	// in a different organization it's switching into.
	GetUserByEmail(ctx context.Context, organizationID, email string) (User, error)
	// ListUsers lists tenantID's Users, keyset-paginated per filter —
	// backs the web console's Users screen (internal/api's
	// listTenantUsersHandler), with each user's role in the page's Roles
	// so callers needn't call GetMembership per user. Ordering is left to
	// the implementation; small per-tenant N, not a hot path.
	ListUsers(ctx context.Context, tenantID string, filter UserListFilter) (UserPage, error)
	// AddMembership upserts userID's role within tenantID — INSERT on
	// first grant, UPDATE on a role change, keyed on the
	// memberships table's (user_id, tenant_id) primary key. Used both by
	// first-login provisioning (internal/githubauth) and by the web
	// console's RBAC screen changing an existing user's role (internal/
	// api's putTenantUserRoleHandler) — the latter is exactly why this
	// upserts rather than erroring on a duplicate key.
	AddMembership(ctx context.Context, userID, tenantID string, role Role) (Membership, error)
	GetMembership(ctx context.Context, userID, tenantID string) (Membership, error)
	// RemoveMembership deletes exactly userID's Membership row in
	// tenantID — the tenant-scoped counterpart to AddMembership — and, in
	// the same transaction, revokes the user's sessions and API tokens in
	// tenantID, so joining the tenant again does not bring them back.
	// Never touches a sibling tenant of the same organization (see
	// DeleteUser's doc for the org-wide operation this is deliberately
	// NOT). MemberStore.RemoveMember adds the last-admin guard and the
	// user's cleanup. Returns ErrNotFound if no such membership exists.
	RemoveMembership(ctx context.Context, userID, tenantID string) error
	// DeleteUser permanently deletes id's User row. This is a real delete,
	// not a soft one, and it is NOT scoped to any one tenant: every
	// Membership this user_id holds goes with it via the database's own
	// ON DELETE CASCADE. Every API token the user created is revoked in
	// the same transaction before the row goes; the rows are kept, with
	// created_by set to NULL (ON DELETE SET NULL). A user who holds an
	// organization membership keeps the row and their tokens, so leaving a
	// tenant never removes an org owner. Returns ErrNotFound if id doesn't
	// exist.
	DeleteUser(ctx context.Context, id string) error

	// CreateInvite pre-authorizes githubLogin for tenantID under role —
	// see Invite's doc. Lower-cases githubLogin before matching/storing
	// (GitHub logins are case-insensitive). Returns
	// ErrInviteAlreadyPending if tenantID already has a live pending
	// invite for the same login.
	CreateInvite(ctx context.Context, tenantID, githubLogin string, role Role, invitedBy string, opts ...InviteOption) (Invite, error)
	// ListInvites returns tenantID's live (unconsumed) pending invites —
	// backs the web console's Users screen "Pending invites" section.
	ListInvites(ctx context.Context, tenantID string) ([]Invite, error)
	// RevokeInvite deletes a pending invite outright — an admin revoking
	// one means "this never happened," distinct from CreateInvite's
	// audit-trail-preserving consume-on-accept (which sets consumed_at
	// rather than deleting). Returns ErrNotFound if inviteID doesn't
	// exist under tenantID or was already accepted: a consumed invite is
	// the audit trail of a join, not something to take back.
	RevokeInvite(ctx context.Context, tenantID, inviteID string) error
	// FindPendingInviteByLogin looks up a live (unconsumed, unexpired)
	// invite by GitHub login (case-insensitive) — internal/githubauth
	// offers it on the onboarding screen of a brand-new GitHub identity.
	// Not tenant-scoped, so more than one tenant can hold a live invite
	// for the same login at once; the oldest-created one is returned,
	// deterministically, with InvitedByEmail filled in when known.
	// Returns ErrNotFound on no match, including an expired or
	// already-consumed invite.
	FindPendingInviteByLogin(ctx context.Context, githubLogin string) (Invite, error)
	// ConsumeInvite marks inviteID accepted (consumed_at = now()) rather
	// than deleting it — preserves an audit trail of who accepted what,
	// matching the org/tenant soft-delete convention used elsewhere.
	// Called by internal/githubauth before it creates the invited GitHub
	// login's User/Membership/Identity, so the invite is the gate: only the
	// caller whose consume matched joins. Returns ErrNotFound if inviteID
	// doesn't exist, is already consumed or has expired.
	ConsumeInvite(ctx context.Context, inviteID string) error
}

// EffectiveSettingsResolver resolves a tenant's effective settings. It is
// satisfied by *CachedEffectiveSettings, or a fixed-response double in tests.
type EffectiveSettingsResolver interface {
	EffectiveSettings(ctx context.Context, tenantID string) (map[string]any, error)
}

// AdvisoryBlockSeverityKey is the advisory block threshold, shared by every
// advisory source. EffectiveSettings gives it floor, not flat-override,
// merge semantics — see severityFloorKeys and floorMergeSeverity below.
// Defined here so this package's merge logic doesn't need to import the
// enterprise submodule to know which key to special-case.
const AdvisoryBlockSeverityKey = settings.KeyAdvisoryBlockSeverity

// severityFloorKeys is EffectiveSettings' exception list to "organization
// always overrides" — see floorMergeSeverity's doc for what these keys get
// instead. Every other settings key (including the sibling
// advisory_block_enabled/advisory_block_first_pull/advisory_fail_closed
// keys — a tenant's own opt-in choice, not an ordinal to compare) keeps the
// plain override rule unchanged.
var severityFloorKeys = map[string]bool{
	AdvisoryBlockSeverityKey: true,
}

// severityRank orders the four severity strings these settings use, low
// to high. "info" is deliberately absent: it is never a valid block
// threshold.
var severityRank = map[string]int{
	"low":      0,
	"moderate": 1,
	"high":     2,
	"critical": 3,
}

// SeverityLevels lists the valid block thresholds, lowest first.
func SeverityLevels() []string { return []string{"low", "moderate", "high", "critical"} }

// ValidSeverity reports whether s is a severity that can be a block
// threshold.
func ValidSeverity(s string) bool {
	_, ok := severityRank[s]
	return ok
}

// severityRankOf resolves v's severityRank, when v is a string
// EffectiveSettings recognizes as a valid severity value — a wrong-typed
// value (e.g. a tenant's stale bool from before this key meant anything)
// reports ok=false, same "wrong-typed means absent" posture every other
// settings accessor in this codebase already takes.
func severityRankOf(v any) (rank int, ok bool) {
	s, isString := v.(string)
	if !isString {
		return 0, false
	}
	rank, ok = severityRank[s]
	return rank, ok
}

// floorMergeSeverity resolves one severityFloorKeys entry: org's value is
// a floor on the severity vocabulary itself (low < moderate < high <
// critical, per severityRank), not a flat pin every tenant gets forced
// to. A tenant's threshold must sit at or above that position — low/
// moderate under a "high" floor would trigger a block on less
// severe findings than the organization wants, and get pulled up to the
// floor. A tenant already at or above the floor (including one that
// goes further towards "critical") keeps its own value untouched.
// Defaults to the org's floor outright when the tenant has no validly-
// ranked value of its own (unset, or a malformed string) to compare it
// against. A malformed org value never wins a comparison it has no
// business winning — it falls back to the tenant's own value instead,
// the same fail-toward-the-tenant posture as an unset one, rather than
// letting a config typo silently override a real tenant choice.
func floorMergeSeverity(orgVal, tenantVal any) any {
	orgRank, orgOK := severityRankOf(orgVal)
	if !orgOK {
		return tenantVal
	}
	tenantRank, tenantOK := severityRankOf(tenantVal)
	if !tenantOK || tenantRank < orgRank {
		return orgVal
	}
	return tenantVal
}

// SeverityFloorViolation names one severityFloorKeys entry a proposed
// tenant settings write set below the organization's floor for that key
// — see ValidateSeverityFloors.
type SeverityFloorViolation struct {
	Key   string
	Floor string
}

// ValidateSeverityFloors checks the severityFloorKeys entries present in
// proposedTenantSettings against orgSettings' floor for each (where the
// organization has set one), returning one SeverityFloorViolation per
// key whose value sits below its floor. Written for
// putTenantSettingsHandler to reject such a write outright (422) rather
// than silently persisting it: floorMergeSeverity would otherwise just
// pull the value back up to the floor on every subsequent
// EffectiveSettings read or advisoryblock evaluation anyway, making
// the write a silent no-op from the caller's perspective — better to say
// so upfront. A malformed value on either side is not a violation — same
// "wrong-typed means absent" posture as floorMergeSeverity itself: only
// a validly-ranked tenant value genuinely below a validly-ranked org
// floor counts.
func ValidateSeverityFloors(proposedTenantSettings, orgSettings map[string]any) []SeverityFloorViolation {
	var violations []SeverityFloorViolation
	for key := range severityFloorKeys {
		tenantVal, present := proposedTenantSettings[key]
		if !present {
			continue
		}
		tenantRank, tenantOK := severityRankOf(tenantVal)
		if !tenantOK {
			continue
		}
		orgVal, hasFloor := orgSettings[key]
		if !hasFloor {
			continue
		}
		orgRank, orgOK := severityRankOf(orgVal)
		if !orgOK {
			continue
		}
		if tenantRank < orgRank {
			violations = append(violations, SeverityFloorViolation{Key: key, Floor: orgVal.(string)})
		}
	}
	return violations
}

// EffectiveSettings resolves tenantID's effective settings: the tenant's
// own settings with the organization's value winning per key on
// conflict — organizations can enforce policy across their tenants. The
// four severityFloorKeys are the one exception: there, the organization
// sets a minimum position on the severity vocabulary (low < moderate <
// high < critical) that a tenant's threshold can't sit below, via
// floorMergeSeverity — and the min-age keys, which merge toward the
// stricter side (see minage.go) — every other key keeps the plain
// override rule.
// See the architecture doc.
func EffectiveSettings(ctx context.Context, tenants Store, orgs org.Store, tenantID string) (map[string]any, error) {
	effective, _, err := resolveSettings(ctx, tenants, orgs, tenantID)
	return effective, err
}

// SessionSettings are the settings a new session's lifetimes come from: its
// tenant's effective settings, or, for an organization session (no tenant),
// the user's organization's own.
func SessionSettings(ctx context.Context, tenants Store, orgs org.Store, userID, tenantID string) (map[string]any, error) {
	if tenantID != "" {
		return EffectiveSettings(ctx, tenants, orgs, tenantID)
	}
	user, err := tenants.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	organization, err := orgs.GetOrganization(ctx, user.OrganizationID)
	if err != nil {
		return nil, err
	}
	return organization.Settings, nil
}

// resolveSettings returns tenantID's effective settings together with the
// organization's own settings, before any tenant value is merged in. Callers
// must not mutate either map.
func resolveSettings(ctx context.Context, tenants Store, orgs org.Store, tenantID string) (effective, orgSettings map[string]any, err error) {
	tenant, err := tenants.GetTenant(ctx, tenantID)
	if err != nil {
		return nil, nil, err
	}
	organization, err := orgs.GetOrganization(ctx, tenant.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	orgSettings = maps.Clone(organization.Settings)
	if orgSettings == nil {
		orgSettings = map[string]any{}
	}

	effective = make(map[string]any, len(tenant.Settings)+len(organization.Settings))
	maps.Copy(effective, tenant.Settings)
	// An org-only key is never honoured from the tenant layer: its value
	// decides whether an organization floor passes, so a tenant setting it
	// would defeat the floor. The organization's own value, if any, is applied
	// by the loop below.
	for k := range effective {
		if settings.IsOrgOnly(k) {
			delete(effective, k)
		}
	}
	// An organization's fetch_mode is a policy for all of its tenants, and a
	// tenant's per-ecosystem overrides would otherwise beat it, since an
	// override wins over the default it refines. The organization's own
	// overrides, if any, are applied by the loop below. Every value, direct
	// included, now means the same fill; the pin keeps what is reported
	// the organization's.
	if _, pinned := organization.Settings[settings.KeyFetchMode]; pinned {
		delete(effective, settings.KeyFetchModeOverrides)
	}
	for k, v := range organization.Settings {
		if severityFloorKeys[k] {
			effective[k] = floorMergeSeverity(v, effective[k])
			continue
		}
		if k == TokenMaxLifetimeDaysKey {
			if merged, ok := ceilingMergeDays(v, effective[k]); ok {
				effective[k] = merged
				continue
			}
		}
		if mergeMinAgeSetting(effective, k, v) || mergeSignatureSetting(effective, k, v) || mergeAttestationSetting(effective, k, v) ||
			mergeReputationSetting(effective, k, v) {
			continue
		}
		effective[k] = v // organization always overrides
	}
	applyMinAgeDefaults(effective, organization.Settings)
	return effective, orgSettings, nil
}

// TokenMaxLifetimeDaysKey is the settings key for the maximum lifetime,
// in days, of a newly issued user API token. Unset means no limit. On an
// organization it is a ceiling: a tenant may set a lower value, never a
// higher one — see ceilingMergeDays and ValidateTokenCeiling.
const TokenMaxLifetimeDaysKey = settings.KeyTokenMaxLifetimeDays

// positiveDays reads v as a whole-or-fractional day count > 0. JSON
// numbers arrive as float64; wrong-typed or non-positive means absent.
func positiveDays(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, n > 0
	case int:
		return float64(n), n > 0
	case int64:
		return float64(n), n > 0
	}
	return 0, false
}

// ceilingMergeDays resolves TokenMaxLifetimeDaysKey: the smaller of the
// org's and tenant's valid values, or whichever one is valid. ok=false
// when neither is valid, leaving EffectiveSettings' default rule to apply.
func ceilingMergeDays(orgVal, tenantVal any) (merged float64, ok bool) {
	o, oOK := positiveDays(orgVal)
	t, tOK := positiveDays(tenantVal)
	switch {
	case oOK && tOK:
		return min(o, t), true
	case oOK:
		return o, true
	case tOK:
		return t, true
	}
	return 0, false
}

// TokenMaxLifetime returns the effective maximum lifetime of a new user
// API token from resolved settings; ok=false means no policy is set.
func TokenMaxLifetimeDays(settings map[string]any) (float64, bool) {
	return positiveDays(settings[TokenMaxLifetimeDaysKey])
}

// TokenMaxLifetime is TokenMaxLifetimeDays as a duration.
func TokenMaxLifetime(settings map[string]any) (time.Duration, bool) {
	days, ok := positiveDays(settings[TokenMaxLifetimeDaysKey])
	if !ok {
		return 0, false
	}
	return time.Duration(days * float64(24*time.Hour)), true
}

// ValidateTokenCeiling reports the organization's ceiling when
// proposedTenantSettings sets TokenMaxLifetimeDaysKey above it. Written
// for putTenantSettingsHandler to reject such a write outright, like
// ValidateSeverityFloors. A malformed value on either side is not a
// violation.
func ValidateTokenCeiling(proposedTenantSettings, orgSettings map[string]any) (ceiling float64, violated bool) {
	t, tOK := positiveDays(proposedTenantSettings[TokenMaxLifetimeDaysKey])
	o, oOK := positiveDays(orgSettings[TokenMaxLifetimeDaysKey])
	if !tOK || !oOK || t <= o {
		return 0, false
	}
	return o, true
}

// ValidateTokenLifetimeSetting reports whether settings' value for
// TokenMaxLifetimeDaysKey, when present, is a positive number.
func ValidateTokenLifetimeSetting(settings map[string]any) bool {
	v, present := settings[TokenMaxLifetimeDaysKey]
	if !present || v == nil {
		return true
	}
	_, ok := positiveDays(v)
	return ok
}
