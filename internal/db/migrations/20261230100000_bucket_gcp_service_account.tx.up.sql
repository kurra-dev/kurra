-- A tenant bucket can be a Google Cloud Storage bucket, reached by
-- impersonating the tenant's own service account: auth_mode
-- 'gcp_service_account', with service_account its email.
ALTER TABLE tenant_storage_buckets
    ADD COLUMN service_account text NOT NULL DEFAULT '',
    DROP CONSTRAINT tenant_storage_buckets_auth_mode_check,
    ADD CONSTRAINT tenant_storage_buckets_auth_mode_check
        CHECK (auth_mode IN ('assume_role', 'static', 'gcp_service_account')),
    DROP CONSTRAINT tenant_storage_buckets_auth_mode_fields_check,
    ADD CONSTRAINT tenant_storage_buckets_auth_mode_fields_check
        CHECK (
            (auth_mode = 'assume_role' AND role_arn IS NOT NULL AND external_id IS NOT NULL)
            OR
            (auth_mode = 'static' AND access_key_id <> '' AND secret_access_key_ciphertext IS NOT NULL)
            OR
            (auth_mode = 'gcp_service_account' AND service_account <> '')
        );
