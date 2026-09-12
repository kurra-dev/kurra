DROP INDEX IF EXISTS tenants_organization_id_active_idx;

DROP INDEX IF EXISTS tenants_slug_active_key;
DROP INDEX IF EXISTS organizations_slug_active_key;

ALTER TABLE tenants       ADD CONSTRAINT tenants_slug_key UNIQUE (slug);
ALTER TABLE organizations ADD CONSTRAINT organizations_slug_key UNIQUE (slug);

ALTER TABLE tenants       DROP COLUMN IF EXISTS deleted_at;
ALTER TABLE organizations DROP COLUMN IF EXISTS deleted_at;
