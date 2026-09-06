package postgres

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/tenancy"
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

// dbMembership carries no Role field: the legacy `role`
// membership_role-enum column was dropped by
// the RBAC model review's Phase 3 cutover migration.
// RoleID (the roles table FK) is the only role a row carries now —
// AddMembership resolves and sets it on every insert/update via
// rbac.Store.ResolveRoleForTenant (Phase 4 — a system role or one of the
// tenant's own custom roles); GetMembership resolves the display role
// name from it via roleNameByID, not a stored enum value.
type dbMembership struct {
	bun.BaseModel `bun:"table:memberships,alias:m"`

	UserID    string    `bun:"user_id,pk"`
	TenantID  string    `bun:"tenant_id,pk"`
	RoleID    string    `bun:"role_id,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull,default:now()"`
}

// toDomain leaves Role (the display name) unset — the caller
// (AddMembership/GetMembership) fills it in from the validated input or a
// roleNameByID lookup. RoleID is set directly from the row: it's the raw
// FK value, no lookup needed.
func (m dbMembership) toDomain() tenancy.Membership {
	return tenancy.Membership{UserID: m.UserID, TenantID: m.TenantID, RoleID: m.RoleID, CreatedAt: m.CreatedAt}
}
