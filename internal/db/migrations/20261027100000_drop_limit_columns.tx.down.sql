SET statement_timeout = 0;

ALTER TABLE organizations
    ADD COLUMN IF NOT EXISTS max_tenants  int NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS max_members  int NOT NULL DEFAULT 0 CHECK (max_members >= 0);

ALTER TABLE tenants
    ADD COLUMN IF NOT EXISTS max_upstreams int NOT NULL DEFAULT 1;

UPDATE permissions SET description = 'View an organization''s own record (name, slug, max_tenants).' WHERE key = 'organizations:read';
UPDATE permissions SET description = 'View a tenant''s own record (name, slug, max_upstreams, organization_id).' WHERE key = 'tenants:read';
