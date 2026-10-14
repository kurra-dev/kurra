package postgres

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/org"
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
	MaxUpstreams   int            `bun:"max_upstreams,notnull,nullzero,default:1"`
	Settings       map[string]any `bun:"settings,type:jsonb"`
	CreatedAt      time.Time      `bun:"created_at,notnull,default:now()"`
	DeletedAt      *time.Time     `bun:"deleted_at"`
	PurgeStartedAt *time.Time     `bun:"purge_started_at"`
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

// dbOrganizationRef mirrors internal/org/postgres's organizations table
// — just enough to scan ListOrganizationsForUser's joined query result
// without importing that package's private row model (same
// cross-table-mirror pattern as dbHostnameClaim in
// internal/upstream/postgres). ProvisionOrganization inserts through it
// too, with the same column defaults as internal/org/postgres.
type dbOrganizationRef struct {
	bun.BaseModel `bun:"table:organizations,alias:o"`

	ID         string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	Name       string         `bun:"name,notnull"`
	MaxTenants int            `bun:"max_tenants,notnull,nullzero,default:1"`
	MaxMembers int            `bun:"max_members,notnull"`
	Settings   map[string]any `bun:"settings,type:jsonb"`
	CreatedAt  time.Time      `bun:"created_at,notnull,default:now()"`
	DeletedAt  *time.Time     `bun:"deleted_at"`
}

func (o dbOrganizationRef) toDomain() org.Organization {
	return org.Organization{
		ID:         o.ID,
		Name:       o.Name,
		MaxTenants: o.MaxTenants,
		MaxMembers: o.MaxMembers,
		Settings:   o.Settings,
		CreatedAt:  o.CreatedAt,
	}
}

type dbUser struct {
	bun.BaseModel `bun:"table:users,alias:u"`

	ID             string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	OrganizationID string    `bun:"organization_id,notnull"`
	Email          string    `bun:"email,notnull"`
	CreatedAt      time.Time `bun:"created_at,notnull,default:now()"`
}

func (u dbUser) toDomain() tenancy.User {
	return tenancy.User{ID: u.ID, OrganizationID: u.OrganizationID, Email: u.Email, CreatedAt: u.CreatedAt}
}

// dbUserWithRole is a dbUser row plus the role name of its membership in
// the tenant being listed.
type dbUserWithRole struct {
	dbUser   `bun:",extend"`
	RoleName string `bun:"role_name"`
}

// dbMembership carries no Role field: the legacy `role`
// membership_role-enum column was dropped by the
// 20260906130000_rbac_role_id_cutover migration. RoleID (the roles table
// FK) is the only role a row carries — AddMembership resolves and sets it
// on every insert/update via rbac.Store.ResolveRoleForTenant (a system
// role or one of the tenant's own custom roles); GetMembership resolves the display role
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

// dbPendingInvite carries no Role field, same reasoning as dbMembership
// above — RoleID (the roles table FK) is the only role a row carries;
// CreateInvite/ListInvites resolve the display role name via
// roleNameByID.
type dbPendingInvite struct {
	bun.BaseModel `bun:"table:pending_invites,alias:pi"`

	ID          string `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID    string `bun:"tenant_id,notnull"`
	GitHubLogin string `bun:"github_login,notnull"`
	// GitHubUserID is the numeric id the login resolved to when the invite
	// was made; empty for an invite made before it was recorded.
	GitHubUserID string     `bun:"github_user_id,notnull,default:''"`
	RoleID       string     `bun:"role_id,notnull"`
	InvitedBy    *string    `bun:"invited_by"`
	ExpiresAt    time.Time  `bun:"expires_at,notnull"`
	ConsumedAt   *time.Time `bun:"consumed_at"`
	CreatedAt    time.Time  `bun:"created_at,notnull,default:now()"`
	// InvitedByEmail is joined in by ListInvites only.
	InvitedByEmail string `bun:"invited_by_email,scanonly"`
}

// toDomain leaves Role (the display name) unset, same as
// dbMembership.toDomain — the caller fills it in via roleNameByID.
func (i dbPendingInvite) toDomain() tenancy.Invite {
	invitedBy := ""
	if i.InvitedBy != nil {
		invitedBy = *i.InvitedBy
	}
	return tenancy.Invite{
		ID:             i.ID,
		TenantID:       i.TenantID,
		GitHubLogin:    i.GitHubLogin,
		GitHubUserID:   i.GitHubUserID,
		RoleID:         i.RoleID,
		InvitedBy:      invitedBy,
		InvitedByEmail: i.InvitedByEmail,
		ExpiresAt:      i.ExpiresAt,
		Expired:        !i.ExpiresAt.After(time.Now()),
		ConsumedAt:     i.ConsumedAt,
		CreatedAt:      i.CreatedAt,
	}
}
