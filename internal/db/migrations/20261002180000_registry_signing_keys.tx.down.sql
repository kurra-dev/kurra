SET statement_timeout = 0;

DROP TABLE IF EXISTS registry_signing_keys;
ALTER TABLE registries DROP CONSTRAINT IF EXISTS registries_id_tenant_key;
