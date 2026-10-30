SET statement_timeout = 0;

ALTER TABLE registry_credentials DROP CONSTRAINT IF EXISTS registry_credentials_upstream_rate_limit;
ALTER TABLE registry_credentials DROP CONSTRAINT IF EXISTS registry_credentials_upstream_rate_limit_pair;
ALTER TABLE registry_credentials DROP COLUMN IF EXISTS upstream_rate_burst;
ALTER TABLE registry_credentials DROP COLUMN IF EXISTS upstream_rate_limit;
