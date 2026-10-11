package auth

import (
	"context"
	"errors"
	"time"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// ErrServicePrincipalNameTaken is returned when a live service principal of
// the tenant already has the name, compared case-insensitively.
var ErrServicePrincipalNameTaken = errors.New("auth: a service principal with this name already exists")

// ErrServicePrincipalDisabled is returned when minting a token for a disabled
// service principal.
var ErrServicePrincipalDisabled = errors.New("auth: service principal is disabled")

// ServicePrincipal is a tenant-owned machine identity. Its tokens belong to
// it rather than to a person, so they outlive any member, and every request
// they make is bounded by the principal's live role.
type ServicePrincipal struct {
	ID          string `json:"id"`
	TenantID    string `json:"tenant_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Role is the ceiling every token of the principal is bounded by: a system role's name or a custom role's.
	Role   tenancy.Role `json:"role" swaggertype:"string"`
	RoleID string       `json:"-"`
	// CreatedBy is the user who created the principal; absent once that
	// user is gone, or for one created by an unattributed token.
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// Disabled principals keep their tokens, but none of them authenticates
	// until the principal is enabled again.
	Disabled   bool       `json:"disabled"`
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
	// TokenCount is the principal's live tokens: neither revoked nor
	// expired. Disabling the principal does not change it.
	TokenCount int `json:"token_count"`
} //@name ServicePrincipal

// ServicePrincipalUpdate changes the fields that are set and keeps the rest.
type ServicePrincipalUpdate struct {
	Name        *string
	Description *string
	RoleID      *string
	Disabled    *bool
}

// ServicePrincipalListFilter pages ListServicePrincipals. Limit <= 0 means the
// default page size.
type ServicePrincipalListFilter struct {
	Cursor string
	Limit  int
}

// ServicePrincipalPage is one page of ListServicePrincipals's results.
type ServicePrincipalPage struct {
	Records    []ServicePrincipal
	NextCursor string
	HasMore    bool
}

// ServicePrincipalStore manages service principals and mints their tokens.
// Every lookup is scoped to tenantID: a principal of another tenant, or a
// deleted one, is tenancy.ErrNotFound.
type ServicePrincipalStore interface {
	CreateServicePrincipal(ctx context.Context, tenantID, name, description, roleID, createdBy string) (ServicePrincipal, error)
	GetServicePrincipal(ctx context.Context, tenantID, id string) (ServicePrincipal, error)
	ListServicePrincipals(ctx context.Context, tenantID string, filter ServicePrincipalListFilter) (ServicePrincipalPage, error)
	UpdateServicePrincipal(ctx context.Context, tenantID, id string, update ServicePrincipalUpdate) (ServicePrincipal, error)
	// DeleteServicePrincipal removes the principal and revokes its live
	// tokens in the same transaction, returning how many it revoked.
	DeleteServicePrincipal(ctx context.Context, tenantID, id string) (int, error)

	// CreateServicePrincipalToken mints a token owned by the principal,
	// holding exactly scope. expiresAt nil means it never expires. The
	// caller must already have checked scope against its own permissions
	// and the principal's role; the store only validates its shape.
	// ErrServicePrincipalDisabled for a disabled principal.
	CreateServicePrincipalToken(ctx context.Context, tenantID, servicePrincipalID, name string, expiresAt *time.Time, scope TokenScope) (Token, error)
	// RevokeServicePrincipalToken revokes tokenID only when it belongs to
	// the principal; tenancy.ErrNotFound otherwise.
	RevokeServicePrincipalToken(ctx context.Context, tenantID, servicePrincipalID, tokenID string) error
}
