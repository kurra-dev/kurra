SET statement_timeout = 0;

-- A session with no tenant is an organization session: the user holds an
-- organization role and no tenant membership, and the session grants only
-- the organization role's permissions.
ALTER TABLE sessions ALTER COLUMN tenant_id DROP NOT NULL;
