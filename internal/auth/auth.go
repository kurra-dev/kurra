// Package auth is bearer/Basic-token authentication for the ecosystem
// fetch path and the admin API. Only a token's hash is ever persisted.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// tokenPrefix marks kurra tokens recognizably, like GitHub's "ghp_".
const tokenPrefix = "cg_"

// ErrInvalidToken is returned when a presented token doesn't match any
// live (non-revoked) token.
var ErrInvalidToken = errors.New("auth: invalid or revoked token")

// Principal is the authenticated identity attached to a request's context
// after a successful token verification.
type Principal struct {
	TenantID       string
	OrganizationID string // resolved via a join at VerifyToken time, not stored on the token itself
	UserID         string // empty for tokens not attributed to a user (e.g. the bootstrap token)
	Role           tenancy.Role
	// RoleID is the verified membership's/token's actual roles.id — the
	// only thing permission resolution keys off since Phase 4 (see
	// the RBAC model review's Phase 4 task list, item 1).
	// Role above stays authoritative for *display* purposes (audit logs,
	// the /me response) — a role's name, unlike its id, isn't necessarily
	// unique once a tenant's custom role can share a name with a system
	// role (see rbac.Store.ResolveRoleForTenant's doc), so RoleID is what
	// every lookup must use instead.
	RoleID string
	// TokenID is the verified token's own ID — distinct from UserID
	// (which identifies the person the token was issued to, and can be
	// empty). Lets enterprise-only per-token scoping (e.g.
	// enterprise/upstreamaccess's TokenScope) key off the token itself
	// rather than the user, since a service-account token often has no
	// UserID at all.
	TokenID string
	// SessionID is the verified session's own opaque id — empty for a
	// bearer-token-authenticated principal (TokenID above is the
	// equivalent there). Backend-defined shape (a Postgres row uuid, a
	// hex-encoded hash for the Valkey-backed store) — never parsed, only
	// compared and echoed back, e.g. to mark "this session" in the web
	// console's Account screen (internal/api's listMySessionsHandler) or
	// to exclude it from "log out of my other sessions"
	// (RevokeAllForUserExcept).
	SessionID string
	// Permissions is this principal's resolved permission set — see
	// the RBAC model review (Phase 2). nil means it was
	// never resolved (no rbac permission resolver wired into the with*Auth
	// path that authenticated this principal); non-nil, even if empty,
	// means a resolver actually ran. internal/api's HasPermission treats
	// these two states differently — see its doc for why that distinction
	// matters. Since Phase 3's cutover this is the only enforcement
	// mechanism (RequireRole/RequireAdminRole are gone); Role/RoleID above
	// are for display and resolution, not enforcement.
	Permissions map[string]struct{}
}

// Token is an issued API token. Plaintext is only ever populated by
// CreateToken's return value — it is never stored or retrievable again.
type Token struct {
	ID        string       `json:"id"`
	TenantID  string       `json:"tenant_id"`
	Name      string       `json:"name"`
	Role      tenancy.Role `json:"role"`
	Plaintext string       `json:"plaintext,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
	// LastUsedAt is nil until VerifyToken succeeds against this token for
	// the first time. Left unset by CreateToken (a brand-new token has
	// never been used); populated by ListTokens.
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	// CreatedBy is the attributed tenancy.User.ID: empty for a token
	// with no attributed user (e.g. the bootstrap admin token, minted
	// outside CreateToken). The web console resolves this to a display
	// name/email itself (it already has the tenant's user list in hand
	// for the "attribute to" picker) rather than this package reaching
	// into tenancy.Store just to resolve one string.
	CreatedBy string `json:"created_by,omitempty"`
}

// TokenListFilter narrows ListTokens's results. Limit <= 0 means the
// default page size (internal/pagination.DefaultLimit).
type TokenListFilter struct {
	Cursor string
	Limit  int
	// CreatedBy, when set, narrows to tokens attributed to that user —
	// the web console's self-service "your tokens" list (internal/api's
	// listMyTokensHandler) uses this rather than tokens:read's tenant-
	// wide GET, both because several system roles lack tokens:read
	// entirely and because a personal list has no business returning
	// anyone else's tokens in the first place.
	CreatedBy string
}

// TokenPage is one page of ListTokens's results.
type TokenPage struct {
	Records    []Token
	NextCursor string
	HasMore    bool
}

// TokenStore issues, verifies, and revokes API tokens.
type TokenStore interface {
	// CreateToken mints a new token. createdBy may be empty for tokens not
	// attributed to a user (the bootstrap admin token).
	CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (Token, error)

	// VerifyToken resolves a presented plaintext token to a Principal, or
	// ErrInvalidToken if it doesn't match a live token.
	VerifyToken(ctx context.Context, plaintext string) (Principal, error)

	// RevokeToken revokes token id, scoped to tenantID so a token from one
	// tenant can't be used to revoke another tenant's token by guessing its ID.
	RevokeToken(ctx context.Context, tenantID, id string) error

	// ListTokens lists tenantID's live (non-revoked) tokens, keyset-
	// paginated per filter — backs the web console's Tokens screen
	// (internal/api's listTokensHandler). Plaintext is always empty; only
	// the hash is ever stored.
	ListTokens(ctx context.Context, tenantID string, filter TokenListFilter) (TokenPage, error)

	// LastUsedForUsers answers "when did a token attributed to each of
	// userIDs last actually authenticate something," scoped to tenantID —
	// the token half of the web console's Access → Users "Last active"
	// column (session.Store.LastSeenForUsers is the other). Considers
	// every token ever attributed to a user, revoked or not, and takes
	// the most recent LastUsedAt among them — a revoked token's past
	// activity is still real activity. A userID with no used token at all
	// (never created one, or created one but never used it) is simply
	// absent from the returned map, never a zero time.Time.
	LastUsedForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error)
}

// GenerateToken returns a new random plaintext token and its storage hash.
func GenerateToken() (plaintext string, hash []byte, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("auth: generate token: %w", err)
	}
	plaintext = tokenPrefix + hex.EncodeToString(raw)
	return plaintext, HashToken(plaintext), nil
}

// HashToken returns the stored form of a plaintext token. Verification
// re-hashes the presented token and compares hashes rather than storing
// plaintext.
func HashToken(plaintext string) []byte {
	sum := sha256.Sum256([]byte(plaintext))
	return sum[:]
}
