package postgres

import (
	"time"

	"github.com/uptrace/bun"
)

// dbSession is the full sessions row — deliberately not the same shape
// as session.Session (no session_hash/revoked_at), same split as
// api_tokens vs. auth.Token. See the architecture doc.
type dbSession struct {
	bun.BaseModel `bun:"table:sessions,alias:sess"`

	ID            string     `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	UserID        string     `bun:"user_id,notnull"`
	TenantID      string     `bun:"tenant_id,notnull"`
	SessionHash   []byte     `bun:"session_hash,notnull"`
	UserAgent     string     `bun:"user_agent,notnull"`
	IP            *string    `bun:"ip,type:inet"`
	CreatedAt     time.Time  `bun:"created_at,notnull,default:now()"`
	LastSeenAt    time.Time  `bun:"last_seen_at,notnull,default:now()"`
	ExpiresAt     time.Time  `bun:"expires_at,notnull"`
	IdleTimeoutMS int64      `bun:"idle_timeout_ms,notnull"`
	RevokedAt     *time.Time `bun:"revoked_at"`
}
