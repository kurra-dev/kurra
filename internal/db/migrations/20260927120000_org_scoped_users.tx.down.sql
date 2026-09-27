SET statement_timeout = 0;

DROP INDEX IF EXISTS idx_github_identities_subject;
ALTER TABLE github_identities DROP CONSTRAINT IF EXISTS github_identities_subject_org_key;
ALTER TABLE github_identities DROP CONSTRAINT IF EXISTS github_identities_pkey;
ALTER TABLE github_identities ADD PRIMARY KEY (external_subject);
ALTER TABLE github_identities DROP COLUMN IF EXISTS organization_id;
ALTER TABLE github_identities DROP COLUMN IF EXISTS id;

-- Lossy: an org-scoped user can have memberships in several tenants, so
-- there's no single "home tenant" to restore. Best-effort picks the
-- oldest membership per user; a user with none is dropped outright. Same
-- no-real-data-to-protect posture as the up migration — acceptable here,
-- not acceptable once this ships with real accounts.
ALTER TABLE users ADD COLUMN tenant_id uuid REFERENCES tenants(id) ON DELETE CASCADE;

UPDATE users u
SET tenant_id = (
    SELECT m.tenant_id FROM memberships m
    WHERE m.user_id = u.id
    ORDER BY m.created_at ASC
    LIMIT 1
);

DELETE FROM users WHERE tenant_id IS NULL;

ALTER TABLE users ALTER COLUMN tenant_id SET NOT NULL;
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_organization_id_email_key;
ALTER TABLE users DROP COLUMN IF EXISTS organization_id;
ALTER TABLE users ADD CONSTRAINT users_tenant_id_email_key UNIQUE (tenant_id, email);
