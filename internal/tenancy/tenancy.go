// Package tenancy is the multi-tenant data model: tenants, projects,
// users, and memberships/roles. Shared-schema multi-tenancy — see
// the architecture doc.
package tenancy

import (
	"context"
	"errors"
	"time"

	"github.com/therealgambo/cachegate/internal/org"
)

// ErrNotFound is returned by Store lookups when the requested row doesn't
// exist.
var ErrNotFound = errors.New("tenancy: not found")

// Role is a membership's permission level, checked only against the admin
// API — see the architecture doc.
type Role string

const (
	RoleAdmin    Role = "admin"
	RoleMember   Role = "member"
	RoleReadOnly Role = "read_only"
)

// Tenant is a business unit/function within an Organization (see
// internal/org) — the isolation boundary for artifacts, tokens, and
// usage, but no longer the top-level billing entity that was before
// Organization existed.
type Tenant struct {
	ID             string
	OrganizationID string
	Name           string
	Slug           string
	MaxUpstreams   int
	Settings       map[string]any
	CreatedAt      time.Time
}

// Project optionally groups artifacts/tokens/usage under a tenant; empty
// means tenant-wide.
type Project struct {
	ID        string
	TenantID  string
	Name      string
	Slug      string
	CreatedAt time.Time
}

// User attributes API tokens to a person — no login flow yet.
type User struct {
	ID        string
	TenantID  string
	Email     string
	CreatedAt time.Time
}

// Membership is a user's role within a tenant.
type Membership struct {
	UserID    string
	TenantID  string
	Role      Role
	CreatedAt time.Time
}

// Store persists tenants, projects, users, and memberships.
type Store interface {
	CreateTenant(ctx context.Context, organizationID, name, slug string) (Tenant, error)
	GetTenant(ctx context.Context, id string) (Tenant, error)
	CountTenants(ctx context.Context) (int, error)
	SetTenantSettings(ctx context.Context, id string, settings map[string]any) error

	CreateProject(ctx context.Context, tenantID, name, slug string) (Project, error)
	GetProject(ctx context.Context, id string) (Project, error)

	CreateUser(ctx context.Context, tenantID, email string) (User, error)
	AddMembership(ctx context.Context, userID, tenantID string, role Role) (Membership, error)
	GetMembership(ctx context.Context, userID, tenantID string) (Membership, error)
}

// EffectiveSettings resolves tenantID's effective settings: the tenant's
// own settings with the organization's value winning per key on
// conflict — organizations can enforce policy across their tenants. No
// specific setting keys are defined yet; this is just the storage +
// override mechanism. See the architecture doc.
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
	for k, v := range tenant.Settings {
		effective[k] = v
	}
	for k, v := range organization.Settings {
		effective[k] = v // organization always overrides
	}
	return effective, nil
}
