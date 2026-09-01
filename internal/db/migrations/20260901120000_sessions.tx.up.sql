SET statement_timeout = 0;

-- Server-side browser sessions (see internal/session and
-- the session auth design) — the cookie analog of api_tokens: an
-- opaque, unsalted-SHA-256-hashed id (same rationale as
-- api_tokens.token_hash; see internal/session.HashSessionID's doc for why
-- that's still appropriate for a high-entropy random value, not a
-- known weakness copied forward), instantly revocable via revoked_at,
-- never storing the plaintext.
--
-- idle_timeout_ms is stored per-row (resolved once at Create time, not
-- re-read from config on every request) so an organization-level
-- override (the session auth design D9) can apply per session
-- without Verify needing to look anything else up. Milliseconds, not
-- seconds: a real idle timeout is always minutes-to-hours, but storing
-- whole seconds would silently truncate any sub-second value to zero —
-- which Verify's "0 means no idle limit" reads as "idle checking off"
-- rather than "expire immediately". expires_at is the absolute cutoff
-- regardless of activity; Verify enforces both.
CREATE TABLE sessions (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    session_hash    bytea NOT NULL UNIQUE,
    user_agent      text NOT NULL DEFAULT '',
    ip              text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    last_seen_at    timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL,
    idle_timeout_ms bigint NOT NULL,
    revoked_at      timestamptz
);

-- Backs RevokeAllForUser (the session auth design D8's force-revoke)
-- and a future "list my sessions" screen.
CREATE INDEX idx_sessions_user ON sessions(user_id);
