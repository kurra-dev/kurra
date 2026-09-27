SET statement_timeout = 0;

-- users moves from tenant-scoped to organization-scoped: one stable
-- users.id per organization, reused across every tenant within that org
-- via memberships(user_id, tenant_id), instead of a distinct users.id per
-- tenant sharing the same email. See the architecture doc.
ALTER TABLE users ADD COLUMN organization_id uuid REFERENCES organizations(id) ON DELETE CASCADE;

UPDATE users u
SET organization_id = t.organization_id
FROM tenants t
WHERE u.tenant_id = t.id;

ALTER TABLE users ALTER COLUMN organization_id SET NOT NULL;

ALTER TABLE users DROP CONSTRAINT users_tenant_id_email_key;
ALTER TABLE users DROP CONSTRAINT users_tenant_id_fkey;
ALTER TABLE users DROP COLUMN tenant_id;

ALTER TABLE users ADD CONSTRAINT users_organization_id_email_key UNIQUE (organization_id, email);

-- github_identities: a single GitHub subject can now legitimately map to
-- N distinct org-scoped users (one per organization it has ever been
-- onboarded/invited into), so external_subject alone can no longer be
-- the primary key.
ALTER TABLE github_identities ADD COLUMN id uuid NOT NULL DEFAULT gen_random_uuid();

ALTER TABLE github_identities ADD COLUMN organization_id uuid REFERENCES organizations(id) ON DELETE CASCADE;

UPDATE github_identities gi
SET organization_id = u.organization_id
FROM users u
WHERE gi.tenancy_user_id = u.id;

ALTER TABLE github_identities ALTER COLUMN organization_id SET NOT NULL;

ALTER TABLE github_identities DROP CONSTRAINT github_identities_pkey;
ALTER TABLE github_identities ADD PRIMARY KEY (id);

-- The fan-out invariant: one identity row per (subject, org) pair.
ALTER TABLE github_identities ADD CONSTRAINT github_identities_subject_org_key UNIQUE (external_subject, organization_id);

-- Backs provision()'s "list every identity this subject has" query.
CREATE INDEX idx_github_identities_subject ON github_identities (external_subject);
