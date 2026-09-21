ALTER TABLE tenant_storage_buckets
    DROP CONSTRAINT tenant_storage_buckets_auth_mode_fields_check,
    DROP CONSTRAINT tenant_storage_buckets_auth_mode_check,
    DROP COLUMN secret_access_key_ciphertext,
    DROP COLUMN access_key_id,
    DROP COLUMN force_path_style,
    DROP COLUMN endpoint,
    DROP COLUMN auth_mode,
    ALTER COLUMN role_arn SET NOT NULL,
    ALTER COLUMN external_id SET NOT NULL;
