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
	TenantID      string     `bun:"tenant_id,nullzero,type:uuid"` // empty for an organization session
	SessionHash   []byte     `bun:"session_hash,notnull"`
	UserAgent     string     `bun:"user_agent,notnull"`
	IP            *string    `bun:"ip,type:inet"`
	CreatedAt     time.Time  `bun:"created_at,notnull,default:now()"`
	AuthTime      time.Time  `bun:"auth_time,notnull,default:now()"`
	LastSeenAt    time.Time  `bun:"last_seen_at,notnull,default:now()"`
	ExpiresAt     time.Time  `bun:"expires_at,notnull"`
	IdleTimeoutMS int64      `bun:"idle_timeout_ms,notnull"`
	RevokedAt     *time.Time `bun:"revoked_at"`
	// RootUserID is the user whose sign-in a session derived across users
	// descends from; nil means the session is its own root.
	RootUserID *string `bun:"root_user_id,type:uuid"`
	// LoginMethod is the login type the session was signed in under; empty
	// where the server runs several.
	LoginMethod string `bun:"login_method,notnull"`
}

// dbSessionRevocation is a row of the revocation fence. A zero tenant_id
// means every one of the user's sessions.
type dbSessionRevocation struct {
	bun.BaseModel `bun:"table:session_revocations,alias:srev"`

	UserID    string    `bun:"user_id,pk,type:uuid"`
	TenantID  string    `bun:"tenant_id,pk,type:uuid"`
	RevokedAt time.Time `bun:"revoked_at,notnull"`
}
