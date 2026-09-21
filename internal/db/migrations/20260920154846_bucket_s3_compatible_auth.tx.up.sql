-- Extends a tenant's own storage bucket beyond AWS-only STS AssumeRole:
-- self-hosted operators (MinIO/RustFS, no AWS account at all) need a
-- custom endpoint and static access-key/secret credentials instead.
-- role_arn/external_id become optional (auth_mode = 'assume_role' only);
-- endpoint/force_path_style/access_key_id/secret_access_key_ciphertext
-- are the auth_mode = 'static' alternative. See internal/bucket.Bucket.
ALTER TABLE tenant_storage_buckets
    ALTER COLUMN role_arn DROP NOT NULL,
    ALTER COLUMN external_id DROP NOT NULL,
    ADD COLUMN auth_mode text NOT NULL DEFAULT 'assume_role',
    ADD COLUMN endpoint text NOT NULL DEFAULT '',
    ADD COLUMN force_path_style boolean NOT NULL DEFAULT false,
    ADD COLUMN access_key_id text NOT NULL DEFAULT '',
    ADD COLUMN secret_access_key_ciphertext bytea,
    ADD CONSTRAINT tenant_storage_buckets_auth_mode_check
        CHECK (auth_mode IN ('assume_role', 'static')),
    ADD CONSTRAINT tenant_storage_buckets_auth_mode_fields_check
        CHECK (
            (auth_mode = 'assume_role' AND role_arn IS NOT NULL AND external_id IS NOT NULL)
            OR
            (auth_mode = 'static' AND access_key_id <> '' AND secret_access_key_ciphertext IS NOT NULL)
        );
