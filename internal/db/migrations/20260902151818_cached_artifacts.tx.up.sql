SET statement_timeout = 0;

-- Per-tenant index of what's actually cached, for search/inspect —
-- storage.Store itself is opaque blobs with nothing else recording
-- checksums, size, or per-artifact access. See the architecture doc.
-- storage_key is the literal cache.storageKey() string; it's the natural
-- upsert conflict target since it's already unique per cached artifact.
CREATE TABLE cached_artifacts (
    id                bigserial PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    project_id        uuid REFERENCES projects(id) ON DELETE CASCADE,
    storage_key       text NOT NULL,
    ecosystem         text NOT NULL,
    name              text NOT NULL,
    version           text NOT NULL,
    path              text NOT NULL,
    upstream_id       uuid REFERENCES oci_upstreams(id) ON DELETE CASCADE,
    size_bytes        bigint NOT NULL,
    sha256            text NOT NULL,
    sha1              text NOT NULL,
    sri               text NOT NULL,
    cached_at         timestamptz NOT NULL DEFAULT now(),
    last_accessed_at  timestamptz NOT NULL DEFAULT now(),
    download_count    bigint NOT NULL DEFAULT 1
);

CREATE UNIQUE INDEX cached_artifacts_storage_key_key ON cached_artifacts (storage_key);
CREATE INDEX cached_artifacts_tenant_search_idx ON cached_artifacts (tenant_id, ecosystem, name);
