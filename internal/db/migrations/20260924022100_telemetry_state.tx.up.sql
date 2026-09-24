SET statement_timeout = 0;

-- Tenant-neutral, one row per deployment — a self-hosted install has
-- exactly one instance_id regardless of how many organizations/tenants
-- it serves, same "no tenant to carry" reasoning
-- enterprise/license.State already documents for license_state. Lives
-- in the base OSS migration set (unlike license_state, which is
-- enterprise-only) since every deployment, OSS included, needs to
-- persist its own instance_id for telemetry reporting — see
-- the telemetry design.
CREATE TABLE telemetry_state (
    id          text PRIMARY KEY,
    instance_id text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
