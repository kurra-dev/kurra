SET statement_timeout = 0;

-- Member (seat) limit per organization, same convention as max_tenants:
-- the row's own value, overridden by a license's limit when one is
-- offered. 0 means unlimited, so existing organizations are unaffected.
ALTER TABLE organizations
    ADD COLUMN max_members int NOT NULL DEFAULT 0 CHECK (max_members >= 0);

-- Backs the live-invite count that reserves a seat, and the inviter join
-- the invites list does.
CREATE INDEX IF NOT EXISTS pending_invites_tenant_live_idx
    ON pending_invites (tenant_id)
    WHERE consumed_at IS NULL;

-- Per-tenant, per-user lookups for the members list's grouped joins.
CREATE INDEX IF NOT EXISTS idx_sessions_tenant_user ON sessions (tenant_id, user_id);
CREATE INDEX IF NOT EXISTS idx_api_tokens_tenant_created_by ON api_tokens (tenant_id, created_by);
