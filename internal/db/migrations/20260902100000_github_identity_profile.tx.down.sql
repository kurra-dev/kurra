SET statement_timeout = 0;

ALTER TABLE github_identities
    DROP COLUMN external_login,
    DROP COLUMN name,
    DROP COLUMN avatar_url;
