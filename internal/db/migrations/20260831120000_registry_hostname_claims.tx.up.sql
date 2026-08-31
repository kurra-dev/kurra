SET statement_timeout = 0;

-- Single source of truth for "is this hostname already spoken for"
-- across every hostname-dispatch concept (mirror upstream, virtual Helm
-- registry, ...). Real docker/helm clients address "<host>/v2/..."
-- literally, so hostname is the entire dispatch key (see
-- internal/upstream) — and Postgres can't express a UNIQUE constraint
-- across two separate tables, which is what oci_upstreams.hostname alone
-- no longer guarantees once a second table (an enterprise-only virtual
-- Helm registry) gets its own hostname column. Write-path only:
-- hostname-dispatch's request-time lookup never queries this table, only
-- creation/deletion of an oci_upstreams row (or, in enterprise, a virtual
-- registry row) does, inside the same transaction as that row's
-- insert/delete. Split out on its own — not part of whatever migration
-- adds the enterprise-only table that also claims hostnames from this
-- ledger — since this table backs core, OSS-only oci_upstreams behavior
-- regardless of whether that enterprise capability is even present. See
-- the architecture doc.
CREATE TABLE registry_hostname_claims (
    hostname   text PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Backfill so the new guard is consistent with what already exists.
INSERT INTO registry_hostname_claims (hostname, tenant_id)
SELECT hostname, tenant_id FROM oci_upstreams;
