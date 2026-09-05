package postgres

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// apiToken is the full api_tokens row — deliberately not the same shape as
// auth.Token, which is a create-response DTO (no token_hash, revoked_at,
// etc.). See the architecture doc.
type apiToken struct {
	bun.BaseModel `bun:"table:api_tokens,alias:tok"`

	ID        string       `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID  string       `bun:"tenant_id,notnull"`
	Name      string       `bun:"name,notnull"`
	TokenHash []byte       `bun:"token_hash,notnull"`
	Role      tenancy.Role `bun:"role,notnull"`
	// RoleID is Phase 1's nullable role_id column (see
	// the RBAC model review) — not read or written by
	// any Store method yet (Phase 2 resolves permissions by Role's name
	// against the system-roles table instead, see internal/rbac), but
	// CreateToken's `Returning("*")` needs a matching struct field to
	// scan the column back into, or bun errors on every insert now that
	// it exists.
	RoleID     *string    `bun:"role_id"`
	CreatedBy  *string    `bun:"created_by"`
	CreatedAt  time.Time  `bun:"created_at,notnull,default:now()"`
	LastUsedAt *time.Time `bun:"last_used_at"`
	RevokedAt  *time.Time `bun:"revoked_at"`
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
