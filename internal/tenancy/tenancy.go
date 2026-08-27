// Package tenancy is the multi-tenant data model: tenants, projects,
// users, and memberships/roles. Shared-schema multi-tenancy — see
// the architecture doc.
package tenancy

import (
	"context"
	"errors"
	"time"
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

// Tenant is the isolation and billing boundary.
type Tenant struct {
	ID        string
	Name      string
	Slug      string
	CreatedAt time.Time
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
	CreateTenant(ctx context.Context, name, slug string) (Tenant, error)
	GetTenant(ctx context.Context, id string) (Tenant, error)
	CountTenants(ctx context.Context) (int, error)

	CreateProject(ctx context.Context, tenantID, name, slug string) (Project, error)
	GetProject(ctx context.Context, id string) (Project, error)

	CreateUser(ctx context.Context, tenantID, email string) (User, error)
	AddMembership(ctx context.Context, userID, tenantID string, role Role) (Membership, error)
	GetMembership(ctx context.Context, userID, tenantID string) (Membership, error)
}
