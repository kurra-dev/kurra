SET statement_timeout = 0;

-- Recreates the empty tables; what they held is not restored.
CREATE TABLE IF NOT EXISTS oci_upstreams (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name          text NOT NULL,
    hostname      text NOT NULL UNIQUE,
    upstream_host text NOT NULL,
    ecosystem     text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_oci_upstreams_tenant ON oci_upstreams(tenant_id);

CREATE TABLE IF NOT EXISTS registry_hostname_claims (
    hostname   text PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS upstream_credentials (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    ecosystem         text NOT NULL,
    upstream_id       uuid,
    scheme            text NOT NULL,
    username          text NOT NULL DEFAULT '',
    secret_ciphertext bytea NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_upstream_credentials_tenant_ecosystem
    ON upstream_credentials(tenant_id, ecosystem)
    WHERE upstream_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_upstream_credentials_upstream
    ON upstream_credentials(upstream_id)
    WHERE upstream_id IS NOT NULL;
