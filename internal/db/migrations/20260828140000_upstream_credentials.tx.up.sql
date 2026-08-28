-- Tenant-supplied credentials cachegate attaches to outbound upstream
-- fetches, instead of always fetching anonymously. One row per
-- (tenant, ecosystem) for the 8 fixed-upstream ecosystems (upstream_id
-- NULL), or one row per tenant-configured OCI upstream (upstream_id set)
-- since internal/upstream already models multiple registries per tenant
-- there. secret_ciphertext is AES-256-GCM (internal/credential's
-- Seal/Open) — cachegate's first *reversible* secret; every other secret
-- (auth.Token) is one-way hashed, but an outbound credential has to be
-- presentable to the upstream again. See the architecture doc.
CREATE TABLE upstream_credentials (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    ecosystem         text NOT NULL,
    upstream_id       uuid REFERENCES oci_upstreams(id) ON DELETE CASCADE,
    scheme            text NOT NULL,
    username          text NOT NULL DEFAULT '',
    secret_ciphertext bytea NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now()
);

-- One credential per fixed-upstream ecosystem per tenant. A plain UNIQUE
-- constraint on (tenant_id, ecosystem, upstream_id) wouldn't do this —
-- Postgres treats NULLs as distinct, so it wouldn't stop two upstream_id
-- IS NULL rows for the same (tenant_id, ecosystem).
CREATE UNIQUE INDEX idx_upstream_credentials_tenant_ecosystem
    ON upstream_credentials(tenant_id, ecosystem)
    WHERE upstream_id IS NULL;

-- One credential per tenant-configured OCI upstream row.
CREATE UNIQUE INDEX idx_upstream_credentials_upstream
    ON upstream_credentials(upstream_id)
    WHERE upstream_id IS NOT NULL;
