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

// Role names a membership/token's system role — one of the five bundles
// internal/rbac's migration seeds. Since the RBAC model review's
// Phase 3 cutover, this is a display/lookup name only: enforcement is
// entirely via the resolved permission set internal/api's
// RequirePermission/RequireAdminPermission/HasPermission check, not a
// comparison against this value or any rank derived from it (Phase 4
// custom roles won't have a Role value at all, only a role_id). Still
// used for the admin API's create/role-change request field, the `/me`
// response, and audit logging — see the architecture doc.
type Role string //@name TenantRole

const (
	RoleAdmin Role = "admin"
	// RoleSecurityManager is a tenant's risk-decision owner (policy
	// configuration, quarantine review/approval — see the product scope doc's
	// Phase 2/3 scanning work), distinct from its infrastructure owner
	// (upstreams, credentials, tokens — RoleAdmin). Bundles the
	// governance/SBOM-policy permissions — see this system role's seed in
	// the RBAC model review.
	RoleSecurityManager Role = "security_manager"
	RoleMember          Role = "member"
	RoleReadOnly        Role = "read_only"
	// RoleAuditor is read access across compliance-relevant surfaces
	// (usage, settings, SBOM, artifacts, OCI images, governance) without
	// operational config visibility (upstreams, credentials) — distinct
	// from RoleReadOnly, which does grant that visibility. Added by the
	// RBAC redesign (see the RBAC model review) to close
	// the "read_only serves two personas" gap it named: a human
	// compliance auditor and a CI/machine token both used RoleReadOnly
	// before this, despite needing different visibility.
	RoleAuditor Role = "auditor"
)

// OrgRole is an organization-scoped role, distinct from Role — a tenant
// admin token doesn't automatically hold one. See internal/api/rbac.go's
// sameOrg and OrgAccessChecker for how this is checked; the memberships
// themselves are enterprise-owned state (see enterprise/orgrbac), not
// modeled anywhere in this package, since org-level RBAC as a whole is an
// enterprise-only capability — this type exists in OSS purely so the
// nil-default OrgAccessChecker interface has something to name.
type OrgRole string //@name OrgRole

const (
	// OrgRoleOwner can perform mutating org-scoped actions: create a
	// tenant, change org settings.
	OrgRoleOwner OrgRole = "owner"
	// OrgRoleAuditor is a read-only, cross-tenant compliance role — see
	// the product scope doc. Today's org-scoped surface has no cross-tenant read
	// endpoint yet for this to distinguish from OrgRoleViewer beyond the
	// existing read-only settings route; it's landed ahead of that surface
	// existing, same posture as RoleSecurityManager below.
	OrgRoleAuditor OrgRole = "auditor"
	// OrgRoleViewer is an ordinary tenant-admin token acting at org scope
	// — read-only for org-scoped routes. Named "viewer", not "member" —
	// see the role naming fix: the wire value
	// "member" used to mean this (an org-scope read-only tier, ranked
	// lowest of OrgRole's three values) while also meaning a genuine
	// tenant-scope write role (Role's own RoleMember, ranked mid-tier),
	// an ambiguous ("member" = opposite privilege levels depending on
	// context) collision contributing/api.md §6 exists to prevent —
	// worse now that the RBAC redesign (1.4) seeds a real `member`
	// system role with that same literal name. Renamed rather than kept:
	// no external consumer commitments existed for either value (see
	// 4.2's own note on confirming that before shipping).
	OrgRoleViewer OrgRole = "viewer"
)

// Tenant is a business unit/function within an Organization (see
// internal/org) — the isolation boundary for artifacts, tokens, and
// usage, but no longer the top-level billing entity that was before
// Organization existed.
type Tenant struct {
	ID             string         `json:"id"`
	OrganizationID string         `json:"organization_id"`
	Name           string         `json:"name"`
	Slug           string         `json:"slug"`
	MaxUpstreams   int            `json:"max_upstreams"`
	Settings       map[string]any `json:"settings,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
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
	Role     Role   `json:"role"`
	// RoleID is the resolved roles.id backing Role — an internal wiring
	// detail (never serialized: session stores need it to populate
	// auth.Principal.RoleID for permission resolution, see
	// the RBAC model review's Phase 4 task list item 1),
	// not part of this type's wire shape.
	RoleID    string    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
} //@name TenantMembership

// Invite pre-authorizes a GitHub login for tenant membership before that
// person has ever signed in — see internal/githubauth's provision(),
// which consumes a matching live invite on that login's first sign-in
// instead of falling through to the ordinary onboarding-required/
// signup-disabled paths. Scoped to one tenant + one role, matching
// Membership's own shape (an org with multiple tenants needs one invite
// per tenant, same as AddMembership does) — see
// the GitHub invite design.
type Invite struct {
	ID          string `json:"id"`
	TenantID    string `json:"tenant_id"`
	GitHubLogin string `json:"github_login"`
	Role        Role   `json:"role"`
	// RoleID is the resolved roles.id backing Role — same internal
	// wiring detail as Membership.RoleID, never serialized.
	RoleID     string     `json:"-"`
	InvitedBy  string     `json:"invited_by,omitempty"` // user id; "" if the inviter was later deleted
	ExpiresAt  time.Time  `json:"expires_at"`
	ConsumedAt *time.Time `json:"consumed_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
} //@name Invite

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
	Role       Role   `json:"role,omitempty"`
} //@name OrgMemberTenant

// UserPage is one page of ListUsers's results.
type UserPage struct {
	Records    []User
	NextCursor string
	HasMore    bool
}

// Store persists tenants, users, and memberships.
type Store interface {
	CreateTenant(ctx context.Context, organizationID, name, slug string) (Tenant, error)
	GetTenant(ctx context.Context, id string) (Tenant, error)
	// GetTenantBySlug looks up a Tenant by its (globally unique) slug
	// rather than its generated id — used by cmd/kurra/github_auth.go to
	// find the tenant bootstrap() seeds (always slug "default") when no
	// KURRA_GITHUB_DEFAULT_TENANT_ID is configured.
	GetTenantBySlug(ctx context.Context, slug string) (Tenant, error)
	// CountTenants is a deployment-wide count — used for bootstrap
	// idempotency, and by cmd/kurra/github_auth.go to confirm "exactly
	// one tenant exists" before defaulting GitHub login to it.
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
	// expected to have already confirmed org-owner access via sameOrg.
	ListTenantsForOrg(ctx context.Context, organizationID string, filter TenantListFilter) (TenantPage, error)
	SetTenantSettings(ctx context.Context, id string, settings map[string]any) error
	// UpdateTenant renames id. Slug is immutable post-creation, same
	// reasoning as org.Store.UpdateOrganization's.
	UpdateTenant(ctx context.Context, id, name string) (Tenant, error)
	// DeleteTenant soft-deletes id. Unlike DeleteOrganization there is no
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
	// GetUser looks up a previously-created User by ID — used to validate
	// that a user_id an admin supplies when minting a token on someone
	// else's behalf actually belongs to the tenant they're calling as
	// (see internal/api's createTokenHandler), not just to attribute the
	// token correctly.
	GetUser(ctx context.Context, id string) (User, error)
	// GetUserByEmail is CreateUser's (organization_id, email) uniqueness
	// constraint read in reverse — used by createTenantSessionHandler to
	// find whether the calling principal's own email also has an account
	// in a different organization it's switching into.
	GetUserByEmail(ctx context.Context, organizationID, email string) (User, error)
	// ListUsers lists tenantID's Users, keyset-paginated per filter —
	// backs the web console's Users screen (internal/api's
	// listTenantUsersHandler). Ordering is left to the implementation;
	// small per-tenant N, not a hot path.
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
	// tenantID — the tenant-scoped counterpart to AddMembership, used by
	// removeTenantUserHandler so removing a user from one tenant can
	// never affect their access to a sibling tenant of the same
	// organization (see DeleteUser's doc for the org-wide operation this
	// is deliberately NOT). Returns ErrNotFound if no such membership
	// exists.
	RemoveMembership(ctx context.Context, userID, tenantID string) error
	// DeleteUser permanently deletes id's User row — used only once a
	// caller (removeTenantUserHandler) has confirmed, via
	// ListTenantsForUserInOrg, that RemoveMembership above already
	// removed this user's last membership in its organization, so there
	// is nothing left for the row to represent. This is a real delete,
	// not a soft one, and it is NOT scoped to any one tenant: every
	// Membership this user_id holds goes with it via the database's own
	// ON DELETE CASCADE (a no-op by the time this is called, given the
	// precondition above), and any API token it created keeps existing
	// with created_by set to NULL (ON DELETE SET NULL) rather than being
	// deleted. Returns ErrNotFound if id doesn't exist.
	DeleteUser(ctx context.Context, id string) error

	// CreateInvite pre-authorizes githubLogin for tenantID under role —
	// see Invite's doc. Lower-cases githubLogin before matching/storing
	// (GitHub logins are case-insensitive). Returns
	// ErrInviteAlreadyPending if tenantID already has a live pending
	// invite for the same login.
	CreateInvite(ctx context.Context, tenantID, githubLogin string, role Role, invitedBy string) (Invite, error)
	// ListInvites returns tenantID's live (unconsumed) pending invites —
	// backs the web console's Users screen "Pending invites" section.
	ListInvites(ctx context.Context, tenantID string) ([]Invite, error)
	// RevokeInvite deletes a pending invite outright — an admin revoking
	// one means "this never happened," distinct from CreateInvite's
	// audit-trail-preserving consume-on-accept (which sets consumed_at
	// rather than deleting). Returns ErrNotFound if inviteID doesn't
	// exist under tenantID.
	RevokeInvite(ctx context.Context, tenantID, inviteID string) error
	// FindPendingInviteByLogin looks up a live (unconsumed, unexpired)
	// invite by GitHub login (case-insensitive) — internal/githubauth's
	// provision() calls this for every brand-new GitHub identity, before
	// falling back to DefaultTenantID/AllowSignup. Not tenant-scoped —
	// the whole point is resolving an identity that doesn't belong
	// anywhere yet — so more than one tenant can hold a live invite for
	// the same login at once; the oldest-created one wins, deterministically.
	// Returns ErrNotFound on no match, including an expired or
	// already-consumed invite.
	FindPendingInviteByLogin(ctx context.Context, githubLogin string) (Invite, error)
	// ConsumeInvite marks inviteID accepted (consumed_at = now()) rather
	// than deleting it — preserves an audit trail of who accepted what,
	// matching the org/tenant soft-delete convention used elsewhere.
	// Called by internal/githubauth's provisionFromInvite once the
	// invited GitHub login's User/Membership/Identity are created.
	// Returns ErrNotFound if inviteID doesn't exist or is already
	// consumed.
	ConsumeInvite(ctx context.Context, inviteID string) error
}

// NpmUpstreamSettingsKey is the EffectiveSettings key a tenant's own
// configured private npm registry base URL is stored under — shared
// between internal/api (npm.go's resolveNpmAdapter) and
// enterprise/advisoryquarantine (Checker.Check's compute-on-miss
// branch), both of which need the same "does this tenant use the shared
// default npm upstream" boundary. See IsDefaultNpmUpstream.
const NpmUpstreamSettingsKey = "npm_upstream_url"

// EffectiveSettingsResolver is the narrow interface IsDefaultNpmUpstream
// needs — satisfied by *CachedEffectiveSettings, or a fixed-response
// double in tests. Structural, not tied to one implementation, same
// posture as cache.SettingsResolver/advisoryquarantine.SettingsResolver.
type EffectiveSettingsResolver interface {
	EffectiveSettings(ctx context.Context, tenantID string) (map[string]any, error)
}

// IsDefaultNpmUpstreamSettings is IsDefaultNpmUpstream's underlying
// predicate over an already-resolved effective-settings map — split out
// so a caller that has already paid for one EffectiveSettings call for
// some other reason (e.g. enterprise/advisoryquarantine.Checker's
// compute-on-miss branch, which also reads its own settings keys out of
// the same map) doesn't have to pay for a second one just to answer this
// question.
func IsDefaultNpmUpstreamSettings(effective map[string]any) bool {
	upstreamURL, ok := effective[NpmUpstreamSettingsKey].(string)
	return !ok || upstreamURL == ""
}

// IsDefaultNpmUpstream reports whether tenantID has no private npm
// upstream configured (NpmUpstreamSettingsKey unset/empty/wrong-typed),
// meaning its npm traffic flows through the shared default upstream
// (registry.npmjs.org) and — critically for a caller like
// enterprise/advisoryquarantine — through the shared, non-tenant-scoped
// advisory cache (internal/advisory) fronting it. A tenant with their
// own configured upstream never flows through that shared cache; its
// advisory data was never meant to apply there. A settings-lookup error
// fails toward "default" (true) — the same fail-open posture
// resolveNpmAdapter itself already has (an error there falls back to the
// default adapter too), not a new tradeoff introduced here.
//
// Resolves its own EffectiveSettings call; see IsDefaultNpmUpstreamSettings
// to reuse an already-resolved map instead.
func IsDefaultNpmUpstream(ctx context.Context, settings EffectiveSettingsResolver, tenantID string) bool {
	if settings == nil {
		return true
	}
	effective, err := settings.EffectiveSettings(ctx, tenantID)
	if err != nil {
		return true
	}
	return IsDefaultNpmUpstreamSettings(effective)
}

// NpmAdvisoryQuarantineSeverityKey/NpmAdvisoryBlockSeverityKey/
// OSVQuarantineSeverityKey/OSVBlockSeverityKey are the four
// enterprise/advisoryquarantine settings keys EffectiveSettings gives
// floor, not flat-override, merge semantics — see severityFloorKeys and
// floorMergeSeverity below. Defined here, not in enterprise/
// advisoryquarantine, so this package's merge logic doesn't need to
// import the enterprise submodule to know which keys to special-case;
// enterprise/advisoryquarantine references these by name instead of
// redefining the strings — same posture as NpmUpstreamSettingsKey above
// (see internal/api/npm.go's own const referencing it).
const (
	NpmAdvisoryQuarantineSeverityKey = "npm_advisory_quarantine_severity"
	NpmAdvisoryBlockSeverityKey      = "npm_advisory_block_severity"
	OSVQuarantineSeverityKey         = "osv_quarantine_severity"
	OSVBlockSeverityKey              = "osv_block_severity"
)

// severityFloorKeys is EffectiveSettings' exception list to "organization
// always overrides" — see floorMergeSeverity's doc for what these four
// keys get instead. Every other settings key (including the sibling
// *_quarantine_enabled/*_block_first_pull/*_fail_closed keys — a
// tenant's own opt-in choice, not an ordinal to compare) keeps the plain
// override rule unchanged.
var severityFloorKeys = map[string]bool{
	NpmAdvisoryQuarantineSeverityKey: true,
	NpmAdvisoryBlockSeverityKey:      true,
	OSVQuarantineSeverityKey:         true,
	OSVBlockSeverityKey:              true,
}

// severityRank orders the four severity strings these settings use, low
// to high — the same "info" is deliberately absent (never a valid
// quarantine/block threshold value — see enterprise/advisoryquarantine's
// parseThresholdSeverity, which this mirrors) four-value vocabulary.
var severityRank = map[string]int{
	"low":      0,
	"moderate": 1,
	"high":     2,
	"critical": 3,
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
// moderate under a "high" floor would trigger quarantine/block on less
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
// EffectiveSettings read or advisoryquarantine evaluation anyway, making
// the write a silent no-op from the caller's perspective — better to say
// so upfront, the same way validateUpstreamOverrideSettings rejects an
// unsafe npm_upstream_url outright instead of letting it through to fail
// later. A malformed value on either side is not a violation — same
// "wrong-typed means absent" posture as floorMergeSeverity itself: only
// a validly-ranked tenant value genuinely below a validly-ranked org
// floor counts.
func ValidateSeverityFloors(proposedTenantSettings, orgSettings map[string]any) []SeverityFloorViolation {
	var violations []SeverityFloorViolation
	for _, key := range [...]string{
		NpmAdvisoryQuarantineSeverityKey,
		NpmAdvisoryBlockSeverityKey,
		OSVQuarantineSeverityKey,
		OSVBlockSeverityKey,
	} {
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
// floorMergeSeverity — every other key keeps the plain override rule.
// See the architecture doc.
func EffectiveSettings(ctx context.Context, tenants Store, orgs org.Store, tenantID string) (map[string]any, error) {
	tenant, err := tenants.GetTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	organization, err := orgs.GetOrganization(ctx, tenant.OrganizationID)
	if err != nil {
		return nil, err
	}

	effective := make(map[string]any, len(tenant.Settings)+len(organization.Settings))
	maps.Copy(effective, tenant.Settings)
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
		effective[k] = v // organization always overrides
	}
	return effective, nil
}

// TokenMaxLifetimeDaysKey is the settings key for the maximum lifetime,
// in days, of a newly issued user API token. Unset means no limit. On an
// organization it is a ceiling: a tenant may set a lower value, never a
// higher one — see ceilingMergeDays and ValidateTokenCeiling.
const TokenMaxLifetimeDaysKey = "token_max_lifetime_days"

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
