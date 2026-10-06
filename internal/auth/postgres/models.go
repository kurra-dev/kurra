package postgres

import (
	"time"

	"github.com/uptrace/bun"
)

// apiToken is the full api_tokens row — deliberately not the same shape as
// auth.Token, which is a create-response DTO (no token_hash, revoked_at,
// etc.). See the architecture doc.
//
// No Role field: the legacy `role` membership_role-enum column was
// dropped by the RBAC model review's Phase 3 cutover
// migration. RoleID (the roles table FK) is the only role a row carries
// now — CreateToken resolves and sets it on every new row via
// rbac.Store.ResolveRoleForTenant (Phase 4 — a system role or one of the
// tenant's own custom roles); VerifyToken/ListTokens resolve the display
// role name from it via roleNameByID, not a stored enum value.
type apiToken struct {
	bun.BaseModel `bun:"table:api_tokens,alias:tok"`

	ID         string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string     `bun:"tenant_id,notnull"`
	Name       string     `bun:"name,notnull"`
	TokenHash  []byte     `bun:"token_hash,notnull"`
	RoleID     string     `bun:"role_id,notnull"`
	CreatedBy  *string    `bun:"created_by"`
	CreatedAt  time.Time  `bun:"created_at,notnull,default:now()"`
	LastUsedAt *time.Time `bun:"last_used_at"`
	RevokedAt  *time.Time `bun:"revoked_at"`
	// ExpiresAt is NULL for every token minted by CreateToken (never
	// expires); only CreateTokenWithExpiry sets it. See auth.TokenExpirer.
	ExpiresAt     *time.Time `bun:"expires_at"`
	RegistryScope string     `bun:"registry_scope,notnull,default:'all'"`
	// ServicePrincipalID is set for a token owned by a service principal,
	// which then has no CreatedBy.
	ServicePrincipalID *string `bun:"service_principal_id"`
}

type servicePrincipal struct {
	bun.BaseModel `bun:"table:service_principals,alias:sp"`

	ID          string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID    string     `bun:"tenant_id,notnull"`
	Name        string     `bun:"name,notnull"`
	Description string     `bun:"description,notnull"`
	RoleID      string     `bun:"role_id,notnull"`
	CreatedBy   *string    `bun:"created_by"`
	CreatedAt   time.Time  `bun:"created_at,notnull,default:now()"`
	UpdatedAt   time.Time  `bun:"updated_at,notnull,default:now()"`
	DisabledAt  *time.Time `bun:"disabled_at"`
	DeletedAt   *time.Time `bun:"deleted_at"`
	// TokenCount is read through liveTokenCountColumn, never written.
	TokenCount int `bun:"token_count,scanonly"`
}

type apiTokenPermission struct {
	bun.BaseModel `bun:"table:api_token_permissions"`

	TokenID       string `bun:"token_id,notnull"`
	PermissionKey string `bun:"permission_key,notnull"`
}

type apiTokenRegistry struct {
	bun.BaseModel `bun:"table:api_token_registries"`

	TokenID    string `bun:"token_id,notnull"`
	TenantID   string `bun:"tenant_id,notnull"`
	RegistryID string `bun:"registry_id,notnull"`
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func strVal(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
