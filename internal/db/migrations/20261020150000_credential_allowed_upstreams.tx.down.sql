SET statement_timeout = 0;

ALTER TABLE registry_credentials DROP COLUMN IF EXISTS allowed_upstreams;
