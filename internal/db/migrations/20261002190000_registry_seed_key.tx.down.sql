SET statement_timeout = 0;

DROP INDEX IF EXISTS registries_seed_key_idx;
ALTER TABLE registries DROP COLUMN IF EXISTS seed_key;
