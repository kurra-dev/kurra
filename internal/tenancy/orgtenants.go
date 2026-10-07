package tenancy

import (
	"context"
	"time"
)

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
// tenant list's counts, its removed-tenant view and tenant restore. The
// admin API falls back to Store.ListTenantsForOrg, with no counts and no
// restore, when the store does not provide it.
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
	// is not removed and ErrSlugTaken when another live tenant has since
	// taken its slug.
	RestoreTenant(ctx context.Context, organizationID, id string) (Tenant, error)
}
