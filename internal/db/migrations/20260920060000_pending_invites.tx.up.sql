SET statement_timeout = 0;

-- Pre-authorizes a GitHub login for tenant membership before that person
-- has ever signed in — see internal/githubauth's provision(): a matching
-- pending invite is consumed on that login's first sign-in instead of
-- falling through to the ordinary onboarding-required/signup-disabled
-- paths. role_id (not a plain role name) so an invite resolves through
-- the same roles table AddMembership does — see
-- the RBAC model review's Phase 3 cutover, which
-- removed the equivalent plain-text role column from memberships/
-- api_tokens in favor of this same role_id join.
CREATE TABLE pending_invites (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    -- GitHub logins are case-insensitive and renameable; store
    -- lower-cased for matching (mirrors github_identities.external_login's
    -- own "display only, never a lookup key" caveat — this table is the
    -- one deliberate exception, since an invite is created before the
    -- invitee's immutable numeric GitHub id is known at all).
    github_login text NOT NULL,
    role_id uuid NOT NULL REFERENCES roles(id),
    invited_by uuid REFERENCES users(id) ON DELETE SET NULL,
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- One live (unconsumed; expiry is filtered in application code, not
-- here — see FindPendingInviteByLogin) pending invite per tenant+login
-- at a time.
CREATE UNIQUE INDEX pending_invites_tenant_login_pending_idx
    ON pending_invites (tenant_id, lower(github_login))
    WHERE consumed_at IS NULL;

CREATE INDEX pending_invites_login_idx ON pending_invites (lower(github_login))
    WHERE consumed_at IS NULL;
