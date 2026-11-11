SET statement_timeout = 0;

DELETE FROM sessions WHERE tenant_id IS NULL;
ALTER TABLE sessions ALTER COLUMN tenant_id SET NOT NULL;
