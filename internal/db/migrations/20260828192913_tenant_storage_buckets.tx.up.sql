-- A tenant's own cross-account S3 bucket — cachegate presigns GET/PUT
-- requests against it instead of proxying bytes itself, and never stores
-- a long-lived secret for it (STS AssumeRole + external_id only). One row
-- per tenant: tenant_id is the primary key, not a separate uuid —
-- "customers own THE bucket", not a collection the way oci_upstreams is.
-- See the architecture doc.
CREATE TABLE tenant_storage_buckets (
    tenant_id   uuid PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    bucket      text NOT NULL,
    region      text NOT NULL,
    role_arn    text NOT NULL,
    external_id text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
