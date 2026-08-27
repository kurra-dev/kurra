package postgres

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/therealgambo/cachegate/internal/tenancy"
)

// apiToken is the full api_tokens row — deliberately not the same shape as
// auth.Token, which is a create-response DTO (no token_hash, revoked_at,
// etc.). See the architecture doc.
type apiToken struct {
	bun.BaseModel `bun:"table:api_tokens,alias:tok"`

	ID         string       `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string       `bun:"tenant_id,notnull"`
	ProjectID  *string      `bun:"project_id"`
	Name       string       `bun:"name,notnull"`
	TokenHash  []byte       `bun:"token_hash,notnull"`
	Role       tenancy.Role `bun:"role,notnull"`
	CreatedBy  *string      `bun:"created_by"`
	CreatedAt  time.Time    `bun:"created_at,notnull,default:now()"`
	LastUsedAt *time.Time   `bun:"last_used_at"`
	RevokedAt  *time.Time   `bun:"revoked_at"`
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
