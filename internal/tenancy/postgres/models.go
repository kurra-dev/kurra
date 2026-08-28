package postgres

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/therealgambo/cachegate/internal/tenancy"
)

// Bun-tagged row models. Kept private to this package rather than tagged
// directly on the tenancy domain types — see the architecture doc.

type dbTenant struct {
	bun.BaseModel `bun:"table:tenants,alias:t"`

	ID             string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	OrganizationID string         `bun:"organization_id,notnull"`
	Name           string         `bun:"name,notnull"`
	Slug           string         `bun:"slug,notnull"`
	MaxUpstreams   int            `bun:"max_upstreams,notnull"`
	Settings       map[string]any `bun:"settings,type:jsonb"`
	CreatedAt      time.Time      `bun:"created_at,notnull,default:now()"`
}

func (t dbTenant) toDomain() tenancy.Tenant {
	return tenancy.Tenant{
		ID:             t.ID,
		OrganizationID: t.OrganizationID,
		Name:           t.Name,
		Slug:           t.Slug,
		MaxUpstreams:   t.MaxUpstreams,
		Settings:       t.Settings,
		CreatedAt:      t.CreatedAt,
	}
}

type dbProject struct {
	bun.BaseModel `bun:"table:projects,alias:p"`

	ID        string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID  string    `bun:"tenant_id,notnull"`
	Name      string    `bun:"name,notnull"`
	Slug      string    `bun:"slug,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull,default:now()"`
}

func (p dbProject) toDomain() tenancy.Project {
	return tenancy.Project{ID: p.ID, TenantID: p.TenantID, Name: p.Name, Slug: p.Slug, CreatedAt: p.CreatedAt}
}

type dbUser struct {
	bun.BaseModel `bun:"table:users,alias:u"`

	ID        string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID  string    `bun:"tenant_id,notnull"`
	Email     string    `bun:"email,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull,default:now()"`
}

func (u dbUser) toDomain() tenancy.User {
	return tenancy.User{ID: u.ID, TenantID: u.TenantID, Email: u.Email, CreatedAt: u.CreatedAt}
}

type dbMembership struct {
	bun.BaseModel `bun:"table:memberships,alias:m"`

	UserID    string       `bun:"user_id,pk"`
	TenantID  string       `bun:"tenant_id,pk"`
	Role      tenancy.Role `bun:"role,notnull"`
	CreatedAt time.Time    `bun:"created_at,notnull,default:now()"`
}

func (m dbMembership) toDomain() tenancy.Membership {
	return tenancy.Membership{UserID: m.UserID, TenantID: m.TenantID, Role: m.Role, CreatedAt: m.CreatedAt}
}
