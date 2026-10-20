package tenancy

import (
	"context"
	"time"
)

// TenantRestoreHook cleans up grants an edition keeps outside the core
// schema (enterprise workload-identity trust policies, SSO mapping rules)
// after a tenant is restored. It runs after the restore transaction commits,
// so it must be idempotent; a tenant with no such rows is a no-op.
type TenantRestoreHook func(ctx context.Context, organizationID, tenantID string) error

// OrgTenant is a tenant as the organization's tenant list shows it: the
// record plus per-tenant counts and, for a removed tenant, when it was
// removed.
type OrgTenant struct {
	Tenant
	// MemberCount is the number of distinct people with an account in the tenant.
	MemberCount int `json:"member_count"`
	// RegistryCount is the number of registries that are not removed.
	RegistryCount int `json:"registry_count"`
	// TokenCount is the number of tokens that are neither revoked nor expired.
	TokenCount int        `json:"token_count"`
	DeletedAt  *time.Time `json:"deleted_at,omitempty"`
	// PurgeStartedAt is set once a purge of the removed tenant has begun. The
	// tenant can no longer be restored; repeating the purge finishes it.
	PurgeStartedAt *time.Time `json:"purge_started_at,omitempty"`
} //@name OrgTenant

// OrgTenantListFilter narrows ListOrgTenants. Limit <= 0 means the default
// page size. IncludeDeleted adds removed tenants to the result.
type OrgTenantListFilter struct {
	Cursor         string
	Limit          int
	IncludeDeleted bool
}

// OrgTenantPage is one page of ListOrgTenants. Total is the number of
// tenants matching the filter across all pages.
type OrgTenantPage struct {
	Records    []OrgTenant
	NextCursor string
	HasMore    bool
	Total      int
}

// OrgTenantStore is the optional extension of Store behind the organization
// tenant list's counts, its removed-tenant view, tenant restore and purge.
// The admin API falls back to Store.ListTenantsForOrg, with no counts, no
// restore and no purge, when the store does not provide it.
type OrgTenantStore interface {
	// ListOrgTenants returns organizationID's tenants ordered by name, with
	// the counts computed in one grouped query rather than per row.
	ListOrgTenants(ctx context.Context, organizationID string, filter OrgTenantListFilter) (OrgTenantPage, error)
	// GetDeletedTenant returns a removed tenant of organizationID, or
	// ErrNotFound when it does not exist, belongs to another organization or
	// is not removed.
	GetDeletedTenant(ctx context.Context, organizationID, id string) (Tenant, error)
	// RestoreTenant brings a removed tenant back. It restores the tenant row
	// only: in the same transaction every token, session, membership and
	// pending invite the tenant held is revoked or removed, so nobody has
	// access until it is granted again. Returns ErrNotFound when the tenant
	// is not removed and ErrPurging when its purge has started.
	// It applies no plan limit; request handlers use RestoreTenantWithinLimit.
	RestoreTenant(ctx context.Context, organizationID, id string) (Tenant, error)
	// RestoreTenantWithinLimit is RestoreTenant that refuses with
	// *planlimit.Error when restoring would pass maxTenants live tenants
	// (0 = unlimited), serialised per organization with CreateTenantWithinLimit.
	// The limit is checked before the tenant is looked up.
	RestoreTenantWithinLimit(ctx context.Context, organizationID, id string, maxTenants int) (Tenant, error)
	// DeletedTenantMemberIDs lists the users holding a membership in the
	// removed tenant id of organizationID: the ones RestoreTenant drops, whose
	// sessions held outside the database must be ended too.
	DeletedTenantMemberIDs(ctx context.Context, organizationID, id string) ([]string, error)
	// GetDeletedTenantBySlug returns the removed tenant of organizationID that
	// holds slug, or ErrNotFound when none does.
	GetDeletedTenantBySlug(ctx context.Context, organizationID, slug string) (Tenant, error)
	// BeginTenantPurge marks a removed tenant as being purged, which ends
	// the possibility of restoring it, and returns when it was marked.
	// Marking an already marked tenant is not an error and keeps the first
	// time, so a purge can be requested again. Returns ErrNotFound when the
	// tenant does not exist, belongs to another organization or is not
	// removed.
	BeginTenantPurge(ctx context.Context, organizationID, id string) (time.Time, error)
	// ListPurgingTenants returns up to limit removed tenants whose purge has
	// begun and not finished, oldest mark first.
	ListPurgingTenants(ctx context.Context, limit int) ([]Tenant, error)
	// FinishTenantPurge deletes the row of a tenant marked by BeginTenantPurge,
	// and with it everything that references the tenant, freeing its slug.
	// Audit events are not tenant rows and stay. Returns ErrNotFound when
	// the tenant is not marked.
	FinishTenantPurge(ctx context.Context, organizationID, id string) error
	// DiscardTenant deletes the row of a live tenant outright, for undoing a
	// create that failed after the row was written. Returns ErrNotFound when
	// the tenant is not a live tenant of organizationID.
	DiscardTenant(ctx context.Context, organizationID, id string) error
}
