SET statement_timeout = 0;

-- What a mirrored platform image's build says about itself: the OCI
-- annotations kurra already holds, and the BuildKit SLSA provenance in the
-- attestation manifest its index lists. Reported by the upstream, never
-- verified. Scoped to the mirror registry, which belongs to one tenant.
CREATE TABLE oci_image_build_info (
    tenant_id            uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id          uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    name                 text NOT NULL,
    manifest_digest      text NOT NULL,

    ann_base_name        text NOT NULL DEFAULT '',
    ann_base_digest      text NOT NULL DEFAULT '',
    ann_source           text NOT NULL DEFAULT '',
    ann_revision         text NOT NULL DEFAULT '',

    state                text NOT NULL DEFAULT 'pending' CHECK (state IN (
        'pending', 'fetched', 'none', 'not_cached', 'unlinked', 'unsupported',
        'too_large', 'malformed', 'error', 'skipped')),
    reason               text NOT NULL DEFAULT '',
    attempts             int NOT NULL DEFAULT 0,
    -- NULL until the platform manifest is pulled: a row the index created
    -- holds annotations only.
    requested_at         timestamptz,
    checked_at           timestamptz,

    attestation_digest   text NOT NULL DEFAULT '',
    statement_digest     text NOT NULL DEFAULT '',
    predicate_type       text NOT NULL DEFAULT '',
    parser_version       int NOT NULL DEFAULT 0,
    builder_id           text NOT NULL DEFAULT '',
    source_repository    text NOT NULL DEFAULT '',
    source_ref           text NOT NULL DEFAULT '',
    source_path          text NOT NULL DEFAULT '',
    materials            jsonb NOT NULL DEFAULT '[]',
    dockerfile           text NOT NULL DEFAULT '',
    dockerfile_truncated boolean NOT NULL DEFAULT false,
    subject_matches      boolean NOT NULL DEFAULT false,

    PRIMARY KEY (registry_id, name, manifest_digest)
);

CREATE INDEX oci_image_build_info_tenant_idx ON oci_image_build_info (tenant_id);

-- For an index entry annotated vnd.docker.reference.type=attestation-manifest,
-- the platform manifest digest it describes (vnd.docker.reference.digest).
ALTER TABLE oci_manifest_entries ADD COLUMN ref_digest text;
