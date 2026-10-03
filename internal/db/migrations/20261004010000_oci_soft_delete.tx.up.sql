SET statement_timeout = 0;

-- Removal of hosted OCI content is a soft delete: a removed manifest keeps its
-- rows (and so its objects) until it is restored or purged, but it is no
-- longer served. removed_at is the time of the removal; tombstoned says an
-- administrator or a DELETE request wrote a digest tombstone with it (cleanup
-- of untagged manifests writes none).
ALTER TABLE oci_repo_manifests
    ADD COLUMN IF NOT EXISTS removed_at timestamptz,
    ADD COLUMN IF NOT EXISTS removed_by text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS tombstoned boolean NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS idx_oci_repo_manifests_removed
    ON oci_repo_manifests(registry_id, removed_at) WHERE removed_at IS NOT NULL;

-- A tag of a removed manifest is removed with it, under the same time, so a
-- restore brings back exactly the tags the removal took.
ALTER TABLE oci_tags ADD COLUMN IF NOT EXISTS removed_at timestamptz;

-- A blob link is hidden while the only manifests of the repository that name
-- the blob are removed; it can then be neither read nor mounted.
ALTER TABLE oci_repo_blobs ADD COLUMN IF NOT EXISTS hidden_at timestamptz;

-- touched_at is the clock of garbage collection's grace period: the last time
-- the digest was pushed, linked or mounted.
ALTER TABLE oci_blobs ADD COLUMN IF NOT EXISTS touched_at timestamptz NOT NULL DEFAULT now();

-- Objects whose rows are gone but which are not deleted from the bucket yet.
-- A delete that fails is retried from here, so no object is forgotten.
CREATE TABLE IF NOT EXISTS oci_pending_deletes (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    storage_key text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (registry_id, storage_key)
);
CREATE INDEX IF NOT EXISTS idx_oci_pending_deletes_tenant ON oci_pending_deletes(tenant_id);
