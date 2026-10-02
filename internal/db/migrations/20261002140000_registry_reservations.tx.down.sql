SET statement_timeout = 0;

DROP TABLE IF EXISTS registry_reserved_names;
ALTER TABLE registries DROP CONSTRAINT IF EXISTS registries_id_tenant_ecosystem_key;
ALTER TABLE registries DROP CONSTRAINT IF EXISTS registries_strict_mode_kind;
ALTER TABLE registries DROP COLUMN IF EXISTS strict_mode;
