SET statement_timeout = 0;

DROP INDEX tenants_slug_key;
CREATE UNIQUE INDEX tenants_slug_active_key ON tenants (slug) WHERE deleted_at IS NULL;

ALTER TABLE tenants DROP CONSTRAINT tenants_purge_requires_deleted;
ALTER TABLE tenants DROP COLUMN purge_started_at;
