SET statement_timeout = 0;

DROP TRIGGER IF EXISTS registries_live_credential ON registries;
DROP FUNCTION IF EXISTS registries_require_live_credential();
ALTER TABLE registries DROP CONSTRAINT IF EXISTS registries_upstream_credential_fk;
DROP TABLE IF EXISTS registry_credentials;
