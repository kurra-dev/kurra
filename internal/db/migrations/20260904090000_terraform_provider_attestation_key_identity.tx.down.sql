SET statement_timeout = 0;

ALTER TABLE terraform_provider_attestations
    DROP COLUMN key_id,
    DROP COLUMN key_name,
    DROP COLUMN key_email,
    DROP COLUMN key_created_at,
    DROP COLUMN key_expires_at;
