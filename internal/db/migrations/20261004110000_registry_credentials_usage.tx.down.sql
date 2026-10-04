SET statement_timeout = 0;

ALTER TABLE registry_credentials
    DROP COLUMN IF EXISTS last_used_at,
    DROP COLUMN IF EXISTS secret_rotated_at;
