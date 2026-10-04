DROP INDEX IF EXISTS idx_apk_packages_content;

ALTER TABLE apk_packages
    DROP COLUMN IF EXISTS purged_at,
    DROP COLUMN IF EXISTS removed_by,
    DROP COLUMN IF EXISTS removed_at;
