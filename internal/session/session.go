// Package session is server-side browser sessions — the cookie-based
// analog of internal/auth's API tokens, for the web UI. A session is
// opaque and server-side, not a stateless JWT, so it can be revoked and
// re-resolved on every request; the cookie carries nothing but its id.
// Postgres is the baseline store.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/settings"
)

// idPrefix marks a session id recognizably in logs, like auth's "kurra_" for
// API tokens.
const idPrefix = "cgs_"

// CookieName is the browser cookie a session id travels in. Shared by
// whichever login flow creates one (internal/githubauth today; an
// enterprise SSO callback later) and internal/api's admin-auth
// middleware, which is the only thing that ever reads it back.
const CookieName = "kurra_session"

// CSRFHeaderName must be present on every state-changing (POST/PUT/
// PATCH/DELETE) request authenticated via CookieName — SameSite=Lax
// alone doesn't cover cross-site GET-with-side-effects, and kurra has no
// CORS middleware, so a cross-origin request can't attach a custom
// header without a preflight that would never succeed here anyway.
const CSRFHeaderName = "X-Kurra-Session"

// ErrInvalidSession is returned when a presented session id doesn't
// resolve to a live session — it doesn't exist, was revoked, or either
// its absolute or idle deadline has passed. Deliberately one error for
// all three cases, same as auth.ErrInvalidToken: a client can't act
// differently on any of them, only re-authenticate.
var ErrInvalidSession = errors.New("session: invalid, expired, or revoked")

// Session is the metadata about one issued browser session, returned
// alongside its plaintext id by Create. Verify doesn't return this shape
// — it resolves straight to the auth.Principal the session currently
// grants, mirroring auth.TokenStore.VerifyToken.
type Session struct {
	ID         string
	UserID     string
	TenantID   string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	UserAgent  string
	IP         string
}

// Store issues, verifies, and revokes browser sessions.
type Store interface {
	// Create mints a new session for userID (a member of tenantID; an
	// empty tenantID is an organization session, see auth.Principal),
	// absolute-expiring maxLifetime from now regardless of activity, and
	// idle-expiring after idleTimeout of no use — whichever comes first
	// (see Verify). userAgent/ip are stored for a future "list my
	// sessions" screen and are not otherwise checked. authTime is the
	// wall-clock time of the originating sign-in: zero for a fresh
	// sign-in (the row's created_at is used), or a derived session's
	// parent auth_time (a tenant switch, an onboarding completion) so the
	// new session's lineage is no newer than the one it descends from —
	// the revocation fence (see Revocations) and the cross-org match both
	// key off it.
	Create(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, authTime time.Time) (plaintext string, sess Session, err error)

	// Verify resolves a presented plaintext session id to the
	// auth.Principal it currently grants. Role is resolved live from the
	// user's current tenant membership, never cached on the session
	// itself — a role change, or the membership being removed entirely,
	// takes effect on the session's very next request rather than
	// waiting for it to expire. Bumps the session's last-seen time best-effort. Returns
	// ErrInvalidSession per this package doc's Session doc.
	Verify(ctx context.Context, plaintext string) (auth.Principal, error)

	// Revoke ends one session (logout) by its plaintext id. A no-op,
	// not an error, if the session is already gone — logout is
	// idempotent.
	Revoke(ctx context.Context, plaintext string) error

	// RevokeAllForUser ends every live session belonging to userID — the
	// force-revoke primitive for a role change or offboarding. It also ends
	// sessions derived from userID's sign-in under other users (see Origin).
	RevokeAllForUser(ctx context.Context, userID string) error

	// RevokeAllForUserInTenant is RevokeAllForUser, scoped to sessions
	// currently active under tenantID — backs the web console's admin
	// "Sign out everywhere" action (internal/api's
	// revokeUserSessionsHandler). Deliberately narrower than
	// RevokeAllForUser: a User row is organization-scoped (see
	// tenancy.User's doc), so the same person can hold a live session
	// under a sibling tenant of the same organization that the caller
	// administering tenantID has no permission on at all — this must
	// never end that one. An empty tenantID ends the user's organization
	// sessions (those with no tenant) instead, as removing their
	// organization role must.
	RevokeAllForUserInTenant(ctx context.Context, userID, tenantID string) error

	// ListSessionsForUser lists userID's live (non-revoked, non-expired)
	// sessions, most-recently-active first — backs the web console's
	// self-service Account screen ("Active sessions", internal/api's
	// listMySessionsHandler). Session.ID is this Store implementation's
	// own opaque identifier (a Postgres row uuid; a hex-encoded hash for
	// the Valkey-backed store) — callers only ever compare or echo it
	// back, never parse it.
	ListSessionsForUser(ctx context.Context, userID string) ([]Session, error)

	// RevokeByID ends one specific session by its Session.ID (not its
	// plaintext, which nothing but the browser holding that cookie ever
	// has) — lets a caller managing one of their OTHER sessions (from
	// ListSessionsForUser's own result) log just that one out. A no-op,
	// not an error, if already gone.
	RevokeByID(ctx context.Context, id string) error

	// RevokeAllForUserExcept is RevokeAllForUser, but leaves exceptID's
	// session live — "log out of my other sessions" (internal/api's
	// self-service Account screen), where exceptID is the caller's own
	// current session (auth.Principal.SessionID). Sessions derived from
	// userID's sign-in under other users are ended too. It writes no
	// revocation stamp, since it keeps a session.
	RevokeAllForUserExcept(ctx context.Context, userID, exceptID string) error

	// LastSeenForUsers answers "when did each of userIDs last actually do
	// something," scoped to tenantID — backs the web console's Access →
	// Users "Last active" column. This is Verify's own best-effort
	// last-seen bump (see its doc), read back in bulk rather than one
	// ListSessionsForUser call per row. Deliberately reflects *any*
	// session's activity, live or since revoked/expired — a session
	// ending doesn't erase the fact that its owner was once active — so
	// this is not filtered the way ListSessionsForUser is. A userID with
	// no session at all for tenantID is simply absent from the returned
	// map, never a zero time.Time; callers render that as "never," not
	// as the Unix epoch.
	LastSeenForUsers(ctx context.Context, tenantID string, userIDs []string) (map[string]time.Time, error)
}

// Origin is the sign-in a session descends from.
type Origin struct {
	// AuthTime is the originating sign-in time; zero means now (a fresh
	// sign-in).
	AuthTime time.Time
	// RootUserID is the user whose sign-in it is. Empty, or the new
	// session's own user, means the session is its own root.
	RootUserID string
}

// DerivedCreator is a Store that records the root user of a session derived
// across users. A Store without it cannot hold such a session.
type DerivedCreator interface {
	CreateDerived(ctx context.Context, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, origin Origin) (plaintext string, sess Session, err error)
}

// ErrLineageUnsupported is returned by CreateFrom when a session derived from
// another user's sign-in is requested of a Store that cannot record it.
var ErrLineageUnsupported = errors.New("session: store cannot record a derived session's origin")

// CreateFrom mints a session from origin. A session that is its own root is
// created exactly as Store.Create does; one derived from another user needs a
// DerivedCreator and fails closed without one, so a revoke of the root user
// can always reach it.
func CreateFrom(ctx context.Context, s Store, userID, tenantID, userAgent, ip string, maxLifetime, idleTimeout time.Duration, origin Origin) (string, Session, error) {
	if origin.RootUserID == "" || origin.RootUserID == userID {
		return s.Create(ctx, userID, tenantID, userAgent, ip, maxLifetime, idleTimeout, origin.AuthTime)
	}
	dc, ok := s.(DerivedCreator)
	if !ok {
		return "", Session{}, ErrLineageUnsupported
	}
	return dc.CreateDerived(ctx, userID, tenantID, userAgent, ip, maxLifetime, idleTimeout, origin)
}

// ZeroTenant is the sentinel tenant id of a user-wide revocation — one
// that fences every one of a user's sessions regardless of tenant.
const ZeroTenant = "00000000-0000-0000-0000-000000000000"

// LoginMethodBound is a Store that records the login type each session was
// signed in under.
type LoginMethodBound interface {
	// RequireLoginMethod stamps every session created from now on with
	// method, and makes Verify refuse a session stamped with any other one:
	// a server that switches login type (auth.mode) ends every older session
	// on its first request, on every replica, with nothing to sweep. Call it
	// once, before the store serves. An empty method stamps and refuses
	// nothing, for a server that runs several login types at once.
	RequireLoginMethod(method string)
}

// OrgSessionFence is the sentinel tenant id that fences a user's
// organization sessions (those with no tenant) and nothing else: removing
// someone's organization role ends those without touching their tenant
// sessions. No tenant has this id.
const OrgSessionFence = "00000000-0000-0000-0000-00000000000f"

// FenceTenant is the tenant a session's revocation stamps are read for: its
// own, or OrgSessionFence for an organization session. A user-wide revoke
// covers both.
func FenceTenant(tenantID string) string {
	if tenantID == "" {
		return OrgSessionFence
	}
	return tenantID
}

// Revocations is the revocation fence behind every Store. A revoke stamps
// the wall-clock time; Verify rejects a session whose auth_time is at or
// before a stamp covering it. It is a stamp comparison, not an
// enumeration, so a session created during a revoke — the tenant-switch
// race, and the lossy Valkey user-index — is fenced the instant it lands.
// Postgres-backed regardless of where sessions themselves live, so the
// Valkey store shares the same fence.
type Revocations interface {
	// StampUser fences every session of userID (zero tenant).
	StampUser(ctx context.Context, userID string) error
	// StampUserTenant fences userID's sessions under tenantID.
	StampUserTenant(ctx context.Context, userID, tenantID string) error
	// RevokedAfter reports the newest user-wide stamp and the newest
	// (userID, tenantID) stamp; a zero time means no such stamp.
	RevokedAfter(ctx context.Context, userID, tenantID string) (userStamp, tenantStamp time.Time, err error)
}

// TableBacked is implemented by a Store whose sessions are rows of the
// Postgres sessions table, so SQL over that table (the members list's
// session figures) sees every session. A store keeping sessions elsewhere
// (Valkey) does not implement it.
type TableBacked interface {
	SessionsInTable() bool
}

// InTable reports whether s keeps its sessions in the Postgres sessions
// table.
func InTable(s Store) bool {
	tb, ok := s.(TableBacked)
	return ok && tb.SessionsInTable()
}

// GenerateSessionID returns a new random plaintext session id and its
// storage hash — the session-cookie analog of auth.GenerateToken.
func GenerateSessionID() (plaintext string, hash []byte, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("session: generate id: %w", err)
	}
	plaintext = idPrefix + hex.EncodeToString(raw)
	return plaintext, HashSessionID(plaintext), nil
}

// HashSessionID returns the stored form of a plaintext session id —
// unsalted SHA-256, deliberately the same choice auth.HashToken already
// made. A salted
// scheme defends a low-entropy, human-chosen secret (a password) against
// a precomputed rainbow-table attack. A session id, like an API token,
// is never human-chosen — it's 256 bits of crypto/rand output the
// caller only ever compares by exact match, so there is no low-entropy
// input for an unsalted hash to expose. Staying consistent with
// HashToken here is a choice, not an oversight.
func HashSessionID(plaintext string) []byte {
	sum := sha256.Sum256([]byte(plaintext))
	return sum[:]
}

// SettingIdleTimeoutMinutesKey/SettingMaxLifetimeMinutesKey are the keys
// ResolveLifetimes reads out of a tenant's or organization's Settings.
// Set via the existing PUT
// /tenants/{tenantID}/settings or PUT /organizations/{orgID}/settings;
// an organization's value wins over its tenant's on conflict, the same
// override rule tenancy.EffectiveSettings already applies to every other
// settings key. Exported so every login flow that creates a session
// (internal/githubauth today, an enterprise SSO callback later) reads
// the exact same key names rather than each inventing its own.
const (
	SettingIdleTimeoutMinutesKey = settings.KeySessionIdleTimeoutMinutes
	SettingMaxLifetimeMinutesKey = settings.KeySessionMaxLifetimeMinutes
)

// ResolveLifetimes reads SettingMaxLifetimeMinutesKey/
// SettingIdleTimeoutMinutesKey out of settings (as returned by
// tenancy.EffectiveSettings — not imported here to keep this package
// dependency-free of tenancy; a caller passes the already-resolved map).
// maxLifetime and idleTimeout are the deployment's policy
// (KURRA_SESSION_*): a tenant or organization may shorten a session below
// it, never lengthen it, and a key that's absent, not a JSON number, or
// not positive leaves the policy as it is. The idle timeout never exceeds
// the lifetime. A login flow should call this rather than reading its own
// configured values directly, so the same limits apply whichever flow
// signed the user in.
func ResolveLifetimes(settings map[string]any, maxLifetime, idleTimeout time.Duration) (time.Duration, time.Duration) {
	maxLifetime = shortenedByMinutes(settings, SettingMaxLifetimeMinutesKey, maxLifetime)
	idleTimeout = shortenedByMinutes(settings, SettingIdleTimeoutMinutesKey, idleTimeout)
	return maxLifetime, min(idleTimeout, maxLifetime)
}

// shortenedByMinutes reads settings[key] as minutes and returns it when it is
// shorter than policy, else policy. Settings values come from JSON (PUT
// .../settings' request body, decoded into map[string]any), so a number
// always arrives as float64 — never int. The comparison is made before the
// conversion to a Duration, which overflows for a large enough number.
func shortenedByMinutes(settings map[string]any, key string, policy time.Duration) time.Duration {
	minutes, ok := settings[key].(float64)
	if !ok || minutes <= 0 {
		return policy
	}
	if d := minutes * float64(time.Minute); d < float64(policy) {
		return time.Duration(d)
	}
	return policy
}
