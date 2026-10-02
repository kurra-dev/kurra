SET statement_timeout = 0;

-- Marks the default mirror registries every tenant is given. seed_key names
-- which default a row is, so a seed that was removed (or purged) is never
-- created again and rows an admin made themselves are never taken for one.
ALTER TABLE registries ADD COLUMN seed_key text;

CREATE UNIQUE INDEX registries_seed_key_idx
    ON registries (tenant_id, seed_key) WHERE seed_key IS NOT NULL;
