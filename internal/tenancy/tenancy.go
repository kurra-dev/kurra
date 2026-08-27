// Package tenancy defines the core multi-tenant data model: tenants,
// projects (an optional grouping under a tenant), users, and their
// memberships/roles. This is shared-schema multi-tenancy — every row in
// every tenant-scoped table carries a tenant_id rather than living in a
// separate schema or database. See the product scope doc's Phase 1 plan for why.
package tenancy

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by Store lookups when the requested row doesn't
// exist.
var ErrNotFound = errors.New("tenancy: not found")

// Role is a membership's permission level. It's checked only against the
// admin API (tenant/project/token/user management) — the ecosystem fetch
// path is gated purely by whether a bearer token is valid, not by role.
type Role string

const (
	RoleAdmin    Role = "admin"
	RoleMember   Role = "member"
	RoleReadOnly Role = "read_only"
)

// Tenant is the isolation and billing boundary. A self-hosted deployment
// has exactly one; the cloud SaaS has many.
type Tenant struct {
	ID        string
	Name      string
	Slug      string
	CreatedAt time.Time
}

// Project optionally groups artifacts/tokens/usage under a tenant. A token
// or usage record with no project is tenant-wide.
type Project struct {
	ID        string
	TenantID  string
	Name      string
	Slug      string
	CreatedAt time.Time
}

// User exists to attribute API tokens (and, later, audit records) to a
// person — there is no login flow yet (see the product scope doc's Phase 1 plan).
type User struct {
	ID        string
	TenantID  string
	Email     string
	CreatedAt time.Time
}

// Membership is a user's role within a tenant, kept as its own row (rather
// than a column on User) so a user can belong to more than one tenant later
// without a schema change.
type Membership struct {
	UserID    string
	TenantID  string
	Role      Role
	CreatedAt time.Time
}

// Store persists tenants, projects, users, and memberships.
type Store interface {
	CreateTenant(ctx context.Context, name, slug string) (Tenant, error)
	GetTenant(ctx context.Context, id string) (Tenant, error)
	CountTenants(ctx context.Context) (int, error)

	CreateProject(ctx context.Context, tenantID, name, slug string) (Project, error)
	GetProject(ctx context.Context, id string) (Project, error)

	CreateUser(ctx context.Context, tenantID, email string) (User, error)
	AddMembership(ctx context.Context, userID, tenantID string, role Role) (Membership, error)
	GetMembership(ctx context.Context, userID, tenantID string) (Membership, error)
}
