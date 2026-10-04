DROP INDEX IF EXISTS idx_apt_packages_content;

ALTER TABLE apt_packages
    DROP COLUMN IF EXISTS purged_at,
    DROP COLUMN IF EXISTS removed_by,
    DROP COLUMN IF EXISTS removed_at;
