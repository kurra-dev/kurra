SET statement_timeout = 0;

-- An upstream credential's own cap on the calls kurra makes with it, from
-- every mirror that references it, on top of the deployment's limits:
-- requests a second and a burst, both set or neither.
ALTER TABLE registry_credentials ADD COLUMN IF NOT EXISTS upstream_rate_limit double precision;
ALTER TABLE registry_credentials ADD COLUMN IF NOT EXISTS upstream_rate_burst integer;
ALTER TABLE registry_credentials ADD CONSTRAINT registry_credentials_upstream_rate_limit_pair CHECK (
    (upstream_rate_limit IS NULL) = (upstream_rate_burst IS NULL)
);
ALTER TABLE registry_credentials ADD CONSTRAINT registry_credentials_upstream_rate_limit CHECK (
    upstream_rate_limit IS NULL
    OR (upstream_rate_limit > 0 AND upstream_rate_limit <= 10000
        AND upstream_rate_burst >= 1 AND upstream_rate_burst <= 10000)
);
