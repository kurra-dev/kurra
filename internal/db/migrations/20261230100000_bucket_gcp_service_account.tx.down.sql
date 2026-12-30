DELETE FROM tenant_storage_buckets WHERE auth_mode = 'gcp_service_account';
ALTER TABLE tenant_storage_buckets
    DROP CONSTRAINT tenant_storage_buckets_auth_mode_fields_check,
    ADD CONSTRAINT tenant_storage_buckets_auth_mode_fields_check
        CHECK (
            (auth_mode = 'assume_role' AND role_arn IS NOT NULL AND external_id IS NOT NULL)
            OR
            (auth_mode = 'static' AND access_key_id <> '' AND secret_access_key_ciphertext IS NOT NULL)
        ),
    DROP CONSTRAINT tenant_storage_buckets_auth_mode_check,
    ADD CONSTRAINT tenant_storage_buckets_auth_mode_check
        CHECK (auth_mode IN ('assume_role', 'static')),
    DROP COLUMN service_account;
