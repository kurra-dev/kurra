SET statement_timeout = 0;

-- The wall-clock time of the originating sign-in. A fresh sign-in sets it to
-- the row's created_at; a derived session (tenant switch, onboarding
-- completion) copies its parent's, so a session's lineage is older than any
-- later re-authentication. Immutable after creation.
ALTER TABLE sessions
    ADD COLUMN auth_time timestamptz NOT NULL DEFAULT now();

UPDATE sessions SET auth_time = created_at;

-- A revocation fence: a session is rejected when a revocation for its user
-- (zero tenant = all tenants) or its (user, tenant) is at or after the
-- session's auth_time. A stamp comparison, not an enumeration, so a session
-- created during a revoke is fenced the instant it lands.
CREATE TABLE session_revocations (
    user_id     uuid        NOT NULL,
    tenant_id   uuid        NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
    revoked_at  timestamptz NOT NULL,
    PRIMARY KEY (user_id, tenant_id)
);
