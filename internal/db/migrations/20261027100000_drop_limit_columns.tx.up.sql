SET statement_timeout = 0;

-- Plan limits are fixed in code (internal/entitlement.Ceilings) and a license
-- may replace them; no limit is read from a row, so editing the database
-- cannot raise one.
ALTER TABLE organizations
    DROP COLUMN IF EXISTS max_tenants,
    DROP COLUMN IF EXISTS max_members;

ALTER TABLE tenants
    DROP COLUMN IF EXISTS max_upstreams;

UPDATE permissions SET description = 'View an organization''s own record (name, slug).' WHERE key = 'organizations:read';
UPDATE permissions SET description = 'View a tenant''s own record (name, slug, organization_id).' WHERE key = 'tenants:read';
