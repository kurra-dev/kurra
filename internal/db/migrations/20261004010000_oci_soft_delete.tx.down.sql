SET statement_timeout = 0;

DROP TABLE IF EXISTS oci_pending_deletes;
ALTER TABLE oci_blobs DROP COLUMN IF EXISTS touched_at;
ALTER TABLE oci_repo_blobs DROP COLUMN IF EXISTS hidden_at;
ALTER TABLE oci_tags DROP COLUMN IF EXISTS removed_at;
DROP INDEX IF EXISTS idx_oci_repo_manifests_removed;
ALTER TABLE oci_repo_manifests
    DROP COLUMN IF EXISTS tombstoned,
    DROP COLUMN IF EXISTS removed_by,
    DROP COLUMN IF EXISTS removed_at;
