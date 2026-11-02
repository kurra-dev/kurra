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
	"strings"
	"time"

	"github.com/kurra-dev/kurra/internal/tenancy"
)

// tokenPrefix marks kurra tokens recognizably, like GitHub's "ghp_".
const tokenPrefix = "kurra_"

// BootstrapTokenName is the fixed name cmd/kurra's bootstrap step gives
// the one-time, unattributed admin token it mints on a fresh, empty
// database. Also the signal instrumentedTokenStore's graduation check
// looks for — a still-live token with this exact name and no
// CreatedBy — to auto-revoke it the moment a real admin token exists.
const BootstrapTokenName = "bootstrap-admin"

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
	// only thing permission resolution keys off. Role above stays authoritative for *display* purposes (audit logs,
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
	// SessionExpiresAt is the verified session's absolute expiry, fixed when
	// it was created; zero for a token. A session minted from this one (a
	// tenant switch) must not outlive it.
	SessionExpiresAt time.Time
	// SessionAuthTime is the wall-clock time of the originating sign-in this
	// session descends from; zero for a bearer token. A session minted from
	// this one carries the same value, so cross-org matching can require a
	// session to be no older than the identity it would match on.
	SessionAuthTime time.Time
	// SessionRootUserID is the user whose sign-in the verified session
	// descends from: its own user for a fresh sign-in, the originating user
	// for a session derived across organizations; empty for a bearer token.
	SessionRootUserID string
	// Permissions is this principal's resolved permission set. nil means
	// it was never resolved (no rbac permission resolver wired into the
	// with*Auth path that authenticated this principal); non-nil, even if
	// empty, means a resolver actually ran. internal/api's HasPermission
	// treats these two states differently — see its doc for why that
	// distinction matters. This is the only enforcement mechanism;
	// Role/RoleID above are for display and resolution, not enforcement.
	Permissions map[string]struct{}
	// OwnerRoleID is the role_id of the token owner's live membership, the
	// ceiling a token's own subset is intersected with. Equals RoleID for the
	// bootstrap token, the one token with no owner. Empty for a session
	// principal.
	OwnerRoleID string
	// TokenPermissions is the token's own permission subset; nil for a
	// principal not authenticated by a token.
	TokenPermissions map[string]struct{}
	// RegistryScope and RegistryIDs restrict which registries a token may
	// touch. RegistryIDs is only meaningful under RegistryScopeSelected.
	RegistryScope RegistryScope
	RegistryIDs   map[string]struct{}
	// BootstrapToken is set for the unattributed token named
	// BootstrapTokenName. Its one org-level use is adding an organization's
	// first owner; see internal/api's createOrgMembershipHandler.
	BootstrapToken bool
	// ServicePrincipalID is the service principal that owns the verified
	// token; empty for any other principal. Such a principal has no
	// UserID, and OwnerRoleID is the service principal's live role.
	ServicePrincipalID string
}

// Actor names p in an audit record: its user, else its service principal,
// else its token. Empty when it has none of them.
func (p Principal) Actor() string {
	switch {
	case p.UserID != "":
		return p.UserID
	case p.ServicePrincipalID != "":
		return ServicePrincipalActorPrefix + p.ServicePrincipalID
	case p.TokenID != "":
		return "token:" + p.TokenID
	}
	return ""
}

// ServicePrincipalActorPrefix starts the audit actor of a service principal,
// followed by its id.
const ServicePrincipalActorPrefix = "service_principal:"

type clientAddressKey struct{}

// WithClientAddress carries the address of a request's client, which stands
// for a principal that names nobody (see PrincipalKey).
func WithClientAddress(ctx context.Context, addr string) context.Context {
	return context.WithValue(ctx, clientAddressKey{}, addr)
}

// PrincipalKey is who p is to the limits a tenant's principals share: its
// Actor, so every token of a user or service principal counts as one, or for
// a principal that names nobody, the client address ctx carries
// ("client:<addr>"). Empty when there is neither.
func PrincipalKey(ctx context.Context, p Principal) string {
	if a := p.Actor(); a != "" {
		return a
	}
	if addr, _ := ctx.Value(clientAddressKey{}).(string); addr != "" {
		return "client:" + addr
	}
	return ""
}

// RegistryScope is whether a token reaches every registry in its tenant or
// only a chosen few.
type RegistryScope string

const (
	RegistryScopeAll      RegistryScope = "all"
	RegistryScopeSelected RegistryScope = "selected"
)

// TokenScope is what a token is allowed to do, chosen at creation.
type TokenScope struct {
	// Permissions are the permission keys the token holds.
	Permissions   []string      `json:"permissions"`
	RegistryScope RegistryScope `json:"registry_scope"`
	// RegistryIDs lists the registries a RegistryScopeSelected token
	// reaches; must be empty under RegistryScopeAll.
	RegistryIDs []string `json:"registry_ids"`
}

// Token is an issued API token. Plaintext is only ever populated by
// CreateToken's return value — it is never stored or retrievable again.
type Token struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	Name     string `json:"name"`
	// Role is a system role's name or a custom role's.
	Role      tenancy.Role `json:"role" swaggertype:"string"`
	Plaintext string       `json:"plaintext,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
	// LastUsedAt is absent until this token is first used, and trails its latest use by up to a minute.
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	// ExpiresAt is absent for a token minted by CreateToken, which never
	// expires — only TokenExpirer.CreateTokenWithExpiry sets it. Once
	// passed, VerifyToken treats the token exactly as it would a revoked
	// one: ErrInvalidToken, no separate error case.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// CreatedBy is the id of the user this token is attributed to.
	// Absent for a token with no attributed user, such as the bootstrap
	// admin token printed on a fresh deployment's first startup.
	CreatedBy string `json:"created_by,omitempty"`
	// ServicePrincipalID is the service principal that owns the token.
	// Absent for a token of a user or an unattributed one; a token never
	// has both this and CreatedBy.
	ServicePrincipalID string `json:"service_principal_id,omitempty"`
	// Scope is the permission subset and registry restriction the token
	// was minted with. Populated by creation and ListTokens.
	Scope TokenScope `json:"scope"`
} //@name ApiToken

// TokenListFilter narrows ListTokens's results. Limit <= 0 means the
// default page size (internal/pagination.DefaultLimit).
type TokenListFilter struct {
	Cursor string
	Limit  int
	// CreatedBy, when set, narrows to tokens attributed to that user —
	// the self-service "your tokens" list (internal/api's
	// listMyTokensHandler) is the only caller exposed over the API.
	CreatedBy string
	// ServicePrincipalID, when set, narrows to that service principal's
	// tokens.
	ServicePrincipalID string
}

// TokenPage is one page of ListTokens's results.
type TokenPage struct {
	Records    []Token
	NextCursor string
	HasMore    bool
}

// TokenCounter is an optional extension of TokenStore: how many live tokens a
// tenant has, which ListTokens would list. Callers type-assert, and show no
// count when a store does not provide it.
type TokenCounter interface {
	CountTokens(ctx context.Context, tenantID string) (int, error)
}

// ErrCountUnsupported is what a wrapper of a TokenStore returns from CountTokens
// when the store it wraps cannot count.
var ErrCountUnsupported = errors.New("auth: the token store cannot count")

// TokenStore issues, verifies, and revokes API tokens.
type TokenStore interface {
	// CreateToken mints a new token. createdBy may be empty for tokens not
	// attributed to a user (the bootstrap admin token).
	CreateToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string) (Token, error)

	// VerifyToken resolves a presented plaintext token to a Principal, or
	// ErrInvalidToken if it doesn't match a live (non-revoked,
	// non-expired) token.
	VerifyToken(ctx context.Context, plaintext string) (Principal, error)

	// RevokeToken revokes token id, scoped to tenantID so a token from one
	// tenant can't be used to revoke another tenant's token by guessing its ID.
	RevokeToken(ctx context.Context, tenantID, id string) error

	// ListTokens lists tenantID's live (non-revoked, non-expired) tokens,
	// keyset-paginated per filter. Plaintext is always empty; only the
	// hash is ever stored. Callers expose it only for the caller's own
	// tokens or a service principal's; no route lists another member's.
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

// TokenExpirer is implemented by a TokenStore that can mint a token
// with a fixed expiry, in addition to CreateToken's default
// never-expiring ones. Kept as a separate, optional interface rather
// than an added parameter on CreateToken itself — a signature change
// there would ripple into every existing TokenStore implementation,
// including test fakes in enterprise/ (a private git submodule this
// package can't reach into to fix up in the same change). A caller
// that specifically needs a short-lived token — the workload-identity
// token exchange this was added for is the first — type-asserts for
// TokenExpirer instead of requiring it from every TokenStore.
// postgres.Store implements it; NewInstrumentedTokenStore's wrapper
// forwards to it when the store it wraps does.
type TokenExpirer interface {
	// CreateTokenWithExpiry mints a token identical to one from
	// CreateToken, except VerifyToken stops resolving it successfully
	// once expiresAt has passed — the same ErrInvalidToken outcome as a
	// revoked token, no separate error case for a caller to handle.
	CreateTokenWithExpiry(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt time.Time) (Token, error)
}

// ScopedTokenCreator is implemented by a TokenStore that can mint a token
// with an explicit TokenScope. Optional for the same reason as
// TokenExpirer; CreateToken and CreateTokenWithExpiry snapshot the role's
// permissions as the subset and reach every registry.
type ScopedTokenCreator interface {
	// CreateScopedToken mints a token holding exactly scope. expiresAt nil
	// means the token never expires. The caller must already have checked
	// scope against the creator's own permissions; the store only
	// validates its shape.
	CreateScopedToken(ctx context.Context, tenantID, name string, role tenancy.Role, createdBy string, expiresAt *time.Time, scope TokenScope) (Token, error)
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

// HasTokenPrefix reports whether s starts with the kurra token prefix. A
// presented token without it can't be one kurra minted, so it is refused
// before any hashing or database lookup.
func HasTokenPrefix(s string) bool {
	return strings.HasPrefix(s, tokenPrefix)
}

// HashToken returns the stored form of a plaintext token. Verification
// re-hashes the presented token and compares hashes rather than storing
// plaintext.
func HashToken(plaintext string) []byte {
	sum := sha256.Sum256([]byte(plaintext))
	return sum[:]
}
